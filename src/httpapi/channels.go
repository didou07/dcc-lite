package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/didou07/dcc-lite/src/config"
)

const (
	maxChannelListBytes = 24 << 20
	maxPiconBytes       = 512 << 10
)

var bouquetRefPattern = regexp.MustCompile(`^[0-9]+:[0-9]+(:[0-9A-Fa-f]+){8}:FROM BOUQUET "[^"\\\x00-\x1f\x7f]{1,300}"( ORDER BY [A-Za-z]+)?$`)

var serviceRefPattern = regexp.MustCompile(`^[0-9]+:[0-9]+(:[0-9A-Fa-f]+){8}:[^\x00-\x20\x7f"'<>\\]{0,900}$`)

var piconRefPattern = regexp.MustCompile(`^([0-9]+(?::[0-9A-Fa-f]+){9}):`)

var piconSlots = make(chan struct{}, 4)

func (s *Server) enabledProfile(w http.ResponseWriter, r *http.Request) (config.Profile, bool) {
	profile, ok := s.app.Profiles.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "device profile not found")
		return profile, false
	}
	if !profile.Enabled {
		writeError(w, http.StatusConflict, "device profile is disabled")
		return profile, false
	}
	return profile, true
}

func (d deviceWeb) getBounded(ctx context.Context, pathAndQuery string, limit int64) (int, []byte, error) {
	return d.viaLegacy(ctx, pathAndQuery, func() (int, []byte, error) { return d.getBoundedRaw(ctx, pathAndQuery, limit) })
}

func (d deviceWeb) getBoundedRaw(ctx context.Context, pathAndQuery string, limit int64) (int, []byte, error) {
	resp, err := d.get(ctx, pathAndQuery)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if int64(len(body)) > limit {
		return resp.StatusCode, nil, errors.New("the receiver's answer is too large")
	}
	return resp.StatusCode, body, nil
}

func writeWebStatus(w http.ResponseWriter, web deviceWeb, status int, err error) bool {
	switch {
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": web.unreachable(err), "code": "web_unreachable"})
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "The receiver's web interface rejected the saved user name or password.", "code": "web_auth"})
	case webUnsupported(status):
		writeWebUnsupported(w)
	case status != http.StatusOK:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("The web interface answered HTTP %d.", status), "code": "web_error"})
	default:
		return false
	}
	return true
}

type channelEntry struct {
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Number int    `json:"number,omitempty"`
	Marker bool   `json:"marker,omitempty"`
	Picon  bool   `json:"picon,omitempty"`
}

type channelBouquet struct {
	Ref      string         `json:"ref"`
	Name     string         `json:"name"`
	Channels []channelEntry `json:"channels"`
}

func serviceFlags(ref string) int {
	parts := strings.SplitN(ref, ":", 3)
	if len(parts) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(parts[1])
	return n
}

func piconFile(ref string) string {
	m := piconRefPattern.FindStringSubmatch(strings.ToUpper(ref))
	if m == nil {
		return ""
	}
	return strings.ReplaceAll(m[1], ":", "_") + ".png"
}

// The receiver runs its web server inside the Enigma2 main loop, so a heavy answer (the whole
// channel list) delays everything queued behind it, remote keys included. Two guards:
//   - the list is cached for a short while and identical requests share one fetch;
//   - heavy requests wait a moment after a key press instead of competing with it.
const channelCacheTTL = 30 * time.Second

type channelCacheEntry struct {
	mu   sync.Mutex
	at   time.Time
	body []byte
}

var channelCache sync.Map // base|path -> *channelCacheEntry

func cachedServices(ctx context.Context, web deviceWeb, path string, refresh bool) (int, []byte, error) {
	v, _ := channelCache.LoadOrStore(web.base+"|"+path, &channelCacheEntry{})
	entry := v.(*channelCacheEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if !refresh && entry.body != nil && time.Since(entry.at) < channelCacheTTL {
		return http.StatusOK, entry.body, nil
	}
	waitKeyQuiet(ctx, web.base)
	status, body, err := web.getBounded(ctx, path, maxChannelListBytes)
	if err == nil && status == http.StatusOK && len(body) <= 8<<20 {
		entry.at, entry.body = time.Now(), body
		pruneChannelCache(web.base + "|" + path)
	} else {
		entry.body = nil
	}
	return status, body, err
}

// pruneChannelCache drops answers that have expired, so lists asked for with many different
// parameters (the programme grid) cannot pile up in memory.
func pruneChannelCache(keep string) {
	channelCache.Range(func(k, v any) bool {
		if k == keep {
			return true
		}
		e := v.(*channelCacheEntry)
		if e.mu.TryLock() {
			if e.body == nil || time.Since(e.at) > channelCacheTTL {
				channelCache.Delete(k)
			}
			e.mu.Unlock()
		}
		return true
	})
}

var lastKeyPress sync.Map // device base -> time.Time

func noteKeyPress(base string) { lastKeyPress.Store(base, time.Now()) }

// waitKeyQuiet pauses a heavy request for up to a second after the latest key press.
func waitKeyQuiet(ctx context.Context, base string) {
	v, ok := lastKeyPress.Load(base)
	if !ok {
		return
	}
	wait := 800*time.Millisecond - time.Since(v.(time.Time))
	if wait <= 0 {
		return
	}
	select {
	case <-time.After(wait):
	case <-ctx.Done():
	}
}

func (s *Server) deviceChannels(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	path := "/api/getallservices"
	params := []string{}
	switch r.URL.Query().Get("type") {
	case "", "tv":
	case "radio":
		params = append(params, "type=radio")
	default:
		writeError(w, http.StatusBadRequest, "type must be tv or radio")
		return
	}
	if r.URL.Query().Get("hide_scanned") == "1" {
		params = append(params, "nolastscanned=1") // skips the huge "Last Scanned" bouquet
	}
	if len(params) > 0 {
		path += "?" + strings.Join(params, "&")
	}
	web := newDeviceWeb(profile, 45*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	status, body, err := cachedServices(ctx, web, path, r.URL.Query().Get("refresh") == "1")
	if writeWebStatus(w, web, status, err) {
		return
	}
	var raw struct {
		Services []struct {
			Ref  string `json:"servicereference"`
			Name string `json:"servicename"`
			Sub  []struct {
				Ref  string          `json:"servicereference"`
				Name string          `json:"servicename"`
				Pos  json.RawMessage `json:"pos"`
			} `json:"subservices"`
		} `json:"services"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "The receiver did not return a channel list.", "code": "web_error"})
		return
	}
	out := make([]channelBouquet, 0, len(raw.Services))
	for _, b := range raw.Services {
		bouquet := channelBouquet{Ref: b.Ref, Name: b.Name, Channels: make([]channelEntry, 0, len(b.Sub))}
		for _, c := range b.Sub {
			if !serviceRefPattern.MatchString(c.Ref) {
				continue
			}
			entry := channelEntry{Ref: c.Ref, Name: strings.TrimSpace(c.Name)}
			if n, err := strconv.Atoi(strings.Trim(string(c.Pos), `"`)); err == nil {
				entry.Number = n
			}
			if serviceFlags(c.Ref)&64 != 0 {
				entry.Marker = true
			} else {
				entry.Picon = piconFile(c.Ref) != ""
			}
			bouquet.Channels = append(bouquet.Channels, entry)
		}
		out = append(out, bouquet)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"bouquets": out})
}

type zapRequest struct {
	Ref  string `json:"ref"`
	Root string `json:"root,omitempty"` // the bouquet the channel was chosen from
}

var bouquetRootPattern = regexp.MustCompile(`^1:7:[0-9]+:0:0:0:0:0:0:0:FROM BOUQUET "[A-Za-z0-9._-]{1,120}" ORDER BY bouquet$`)

func (s *Server) deviceZap(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	var input zapRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ref := strings.TrimSpace(input.Ref)
	if !serviceRefPattern.MatchString(ref) || serviceFlags(ref)&64 != 0 {
		writeError(w, http.StatusBadRequest, "not a channel reference")
		return
	}
	web := newDeviceWeb(profile, 10*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	noteKeyPress(web.base)
	path := "/api/zap?sRef=" + url.QueryEscape(ref)
	if root := strings.TrimSpace(input.Root); bouquetRootPattern.MatchString(root) {
		path += "&root=" + url.QueryEscape(root)
	}
	status, body, err := web.pressFallback(ctx, path)
	if writeWebFailure(w, web, status, body, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type currentEvent struct {
	Title     string `json:"title"`
	Begin     int64  `json:"begin,omitempty"`
	Duration  int64  `json:"duration,omitempty"`
	Remaining int64  `json:"remaining,omitempty"`
}

func (s *Server) deviceCurrent(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	web := newDeviceWeb(profile, 6*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	status, body, err := web.getBounded(ctx, "/api/getcurrent", 1<<20)
	if writeWebStatus(w, web, status, err) {
		return
	}
	type rawEvent struct {
		Title     string          `json:"title"`
		Begin     json.RawMessage `json:"begin_timestamp"`
		Duration  json.RawMessage `json:"duration_sec"`
		Remaining json.RawMessage `json:"remaining"`
	}
	var raw struct {
		Info struct {
			Ref  string `json:"ref"`
			Name string `json:"name"`
		} `json:"info"`
		Now  rawEvent `json:"now"`
		Next rawEvent `json:"next"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "The receiver did not describe the current channel.", "code": "web_error"})
		return
	}
	num := func(m json.RawMessage) int64 {
		v, _ := strconv.ParseInt(strings.Trim(string(m), `" `), 10, 64)
		return v
	}
	event := func(e rawEvent) *currentEvent {
		title := strings.TrimSpace(e.Title)
		if title == "" {
			return nil
		}
		return &currentEvent{Title: title, Begin: num(e.Begin), Duration: num(e.Duration), Remaining: num(e.Remaining)}
	}
	ref := raw.Info.Ref
	if !serviceRefPattern.MatchString(ref) {
		ref = ""
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ref": ref, "name": strings.TrimSpace(raw.Info.Name), "now": event(raw.Now), "next": event(raw.Next), "standby": deviceStandby(ctx, web)})
}

func (s *Server) devicePicon(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	ref := r.URL.Query().Get("ref")
	name := r.URL.Query().Get("name")
	candidates := piconCandidates(ref, name)
	if len(candidates) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	key := profile.ID + "|" + profile.Host + "|" + ref + "|" + name
	if file, known := piconCache.get(key); known {
		if file == "" {
			w.Header().Set("Cache-Control", "private, max-age=300")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		candidates = []string{file}
	}
	select {
	case piconSlots <- struct{}{}:
		defer func() { <-piconSlots }()
	case <-r.Context().Done():
		return
	}
	web := newDeviceWeb(profile, 6*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	unreachable := false
	for _, file := range candidates {
		status, body, err := web.getBounded(ctx, "/picon/"+file, maxPiconBytes)
		if err != nil {
			unreachable = true
			break
		}
		if status != http.StatusOK || len(body) < 8 || string(body[1:4]) != "PNG" {
			continue
		}
		piconCache.put(key, file)
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
		return
	}
	if !unreachable && ctx.Err() == nil {
		piconCache.put(key, "")
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusNoContent)
}

type epgNowEntry struct {
	Title    string `json:"title"`
	Begin    int64  `json:"begin"`
	Duration int64  `json:"duration"`
}

func (s *Server) deviceEPGNow(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	bouquet := strings.TrimSpace(r.URL.Query().Get("bouquet"))
	if !bouquetRefPattern.MatchString(bouquet) {
		writeError(w, http.StatusBadRequest, "not a bouquet reference")
		return
	}
	web := newDeviceWeb(profile, 20*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	waitKeyQuiet(ctx, web.base)
	status, body, err := web.getBounded(ctx, "/api/epgnow?bRef="+url.QueryEscape(bouquet), maxChannelListBytes)
	if writeWebStatus(w, web, status, err) {
		return
	}
	var raw struct {
		Events []struct {
			Ref      string          `json:"sref"`
			Title    string          `json:"title"`
			Begin    json.RawMessage `json:"begin_timestamp"`
			Duration json.RawMessage `json:"duration_sec"`
			Now      json.RawMessage `json:"now_timestamp"`
		} `json:"events"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "The receiver did not return the programme guide.", "code": "web_error"})
		return
	}
	num := func(m json.RawMessage) int64 {
		v, _ := strconv.ParseInt(strings.Trim(string(m), `" `), 10, 64)
		return v
	}
	events := make(map[string]epgNowEntry, len(raw.Events))
	now := time.Now().Unix()
	for _, e := range raw.Events {
		title := strings.TrimSpace(e.Title)
		if title == "" || !serviceRefPattern.MatchString(e.Ref) {
			continue
		}
		events[e.Ref] = epgNowEntry{Title: title, Begin: num(e.Begin), Duration: num(e.Duration)}
		if n := num(e.Now); n > 0 {
			now = n
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"now": now, "events": events})
}

var powerActions = map[string]string{
	"toggle": "0", "deep": "1", "reboot": "2", "restart_gui": "3", "wakeup": "4", "standby": "5",
}

type powerRequest struct {
	Action string `json:"action"`
}

func (s *Server) devicePower(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	var input powerRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	action := strings.ToLower(strings.TrimSpace(input.Action))
	path := ""
	if action == "reload" {
		path = "/api/servicelistreload?mode=0"
	} else if state, known := powerActions[action]; known {
		path = "/api/powerstate?newstate=" + state
	} else {
		writeError(w, http.StatusBadRequest, "unknown power action")
		return
	}
	web := newDeviceWeb(profile, 10*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	devLog.Info("power command", "device", profile.Name, "host", profile.Host, "action", action)
	status, body, err := web.press(ctx, path)

	if err != nil && (action == "deep" || action == "reboot" || action == "restart_gui") {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if writeWebFailure(w, web, status, body, err) {
		return
	}
	if action == "reload" {
		piconCache.forget()
	}

	var reply struct {
		InStandby *bool `json:"instandby"`
	}
	resp := map[string]any{"ok": true}
	if json.Unmarshal(body, &reply) == nil && reply.InStandby != nil {
		resp["standby"] = *reply.InStandby
	}
	writeJSON(w, http.StatusOK, resp)
}

func deviceStandby(ctx context.Context, web deviceWeb) *bool {
	status, body, err := web.press(ctx, "/api/powerstate")
	if err != nil || status != http.StatusOK {
		return nil
	}
	var reply struct {
		InStandby *bool `json:"instandby"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return nil
	}
	return reply.InStandby
}
