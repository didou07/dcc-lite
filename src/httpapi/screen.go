package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	grabTimeout     = 90 * time.Second
	grabMinInterval = 250 * time.Millisecond
	grabFailPause   = 5 * time.Second
	grabFailPauseMx = 30 * time.Second
	grabGap         = 120 * time.Millisecond
)

type grabState struct {
	gate    chan struct{}
	mu      sync.Mutex
	lastAt  time.Time
	lastKey string
	last    []byte
	failAt  time.Time
	streak  int
	failMsg string
	doneAt  time.Time
	found   bool
	idx     int
	kind    string
}

var grabStates sync.Map

func grabStateFor(base string) *grabState {
	if v, ok := grabStates.Load(base); ok {
		return v.(*grabState)
	}
	v, _ := grabStates.LoadOrStore(base, &grabState{gate: make(chan struct{}, 1)})
	return v.(*grabState)
}

type grabError struct {
	code, msg string
}

func (g *grabState) coolingDown() (string, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.streak == 0 {
		return "", 0
	}
	pause := time.Duration(g.streak) * grabFailPause
	if pause > grabFailPauseMx {
		pause = grabFailPauseMx
	}
	if left := pause - time.Since(g.failAt); left > 0 {
		return g.failMsg, left
	}
	return "", 0
}

func (g *grabState) fail(msg string) {
	g.mu.Lock()
	g.streak++
	g.failAt = time.Now()
	g.failMsg = msg
	g.mu.Unlock()
}

func (g *grabState) ok(key string, body []byte) {
	g.mu.Lock()
	g.streak = 0
	g.lastAt = time.Now()
	g.lastKey = key
	g.last = body
	g.mu.Unlock()
}

func (g *grabState) cached(key string) []byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.last != nil && g.lastKey == key && time.Since(g.lastAt) < grabMinInterval {
		return g.last
	}
	return nil
}

// fetchGrab returns the picture and how long the receiver itself took to produce it
// (zero when the picture came from the short cache).
func fetchGrab(ctx context.Context, web deviceWeb, mode string, width int, fresh bool) ([]byte, time.Duration, *grabError) {
	st := grabStateFor(web.base)
	key := fmt.Sprintf("%s/%d", mode, width)
	if msg, left := st.coolingDown(); left > 0 {
		return nil, 0, &grabError{"web_error", fmt.Sprintf("%s Pausing for %d s.", msg, int(left.Seconds())+1)}
	}
	select {
	case st.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, 0, &grabError{"web_error", "cancelled"}
	}
	defer func() {
		st.mu.Lock()
		st.doneAt = time.Now()
		st.mu.Unlock()
		<-st.gate
	}()
	st.mu.Lock()
	wait := grabGap - time.Since(st.doneAt)
	st.mu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, 0, &grabError{"web_error", "cancelled"}
		}
	}
	if body := st.cached(key); body != nil && !fresh {
		return body, 0, nil
	}
	if msg, left := st.coolingDown(); left > 0 {
		return nil, 0, &grabError{"web_error", fmt.Sprintf("%s Pausing for %d s.", msg, int(left.Seconds())+1)}
	}
	upstream, cancel := context.WithTimeout(context.WithoutCancel(ctx), grabTimeout)
	defer cancel()
	began := time.Now()
	body, gerr := grabOnce(upstream, web, st, mode, width)
	if gerr != nil {
		return nil, 0, gerr
	}
	st.ok(key, body)
	return body, time.Since(began), nil
}

const maxScreenBytes = 16 << 20

func freezeFrameSupported(width int) bool {
	return width == 720 || width == 1280 || width == 1920 || width == 3840
}

func freezeFrameWidth(width int) int {
	for _, w := range []int{720, 1280, 1920, 3840} {
		if width <= w {
			return w
		}
	}
	return 3840
}

func dreamOSResolution(width int) string {
	switch width {
	case 720:
		return "720x576"
	case 1280:
		return "1280x720"
	case 1920:
		return "1920x1080"
	}
	height := (width * 9 / 16) / 2 * 2
	return fmt.Sprintf("%dx%d", width, height)
}

func dreamOSFreezeFramePath(mode string, width int, method string) (string, bool) {
	if !freezeFrameSupported(width) {
		return "", false
	}
	format := "jpg"
	if mode == "osd" {
		format = "png"
	}
	return fmt.Sprintf("/freezeframe?screenshot=%s&resolution=%s&format=%s&method=%s&refresh=&grab=Download", mode, dreamOSResolution(width), format, method), true
}

func screenMemoName(addr string) string {
	if strings.HasPrefix(addr, "/freezeframe") {
		return addr
	}
	return pathOnly(addr)
}

func dreamOSScreenshotPath(mode string, width int) string {
	format := "format=jpg&jpgquali=90"
	if mode == "osd" {
		format = "format=png"
	}
	what := "osd=&video="
	switch mode {
	case "video":
		what = "video="
	case "osd":
		what = "osd="
	}
	return "/screenshot?" + format + "&res=" + dreamOSResolution(width) + "&" + what
}

func dreamOSGrabPath(mode string, width int) string {
	format := "format=jpg&jpgquali=90"
	if mode == "osd" {
		format = "format=png"
	}
	what := ""
	switch mode {
	case "video":
		what = "&v="
	case "osd":
		what = "&o="
	}
	file := url.QueryEscape("/tmp/" + strconv.FormatInt(time.Now().UnixMilli(), 10))
	return "/grab?" + format + "&r=" + strconv.Itoa(width) + what + "&filename=" + file
}

func grabAddresses(mode string, width int, kind string) []string {
	if kind != "dreamos" {
		// The OSD alone needs a PNG (transparency).
		format := "jpg"
		if mode == "osd" {
			format = "png"
		}
		return []string{fmt.Sprintf("/grab?format=%s&mode=%s&r=%d", format, mode, width)}
	}
	var out []string
	w := freezeFrameWidth(width)
	if p, ok := dreamOSFreezeFramePath(mode, w, "auto"); ok {
		out = append(out, p)
	}
	if w > 1920 {
		if p, ok := dreamOSFreezeFramePath(mode, 1920, "auto"); ok {
			out = append(out, p)
		}
	}
	fw := w
	if fw > 1920 {
		fw = 1920
	}
	if p, ok := dreamOSFreezeFramePath(mode, fw, "ffmpeg"); ok {
		out = append(out, p)
	}
	out = append(out, dreamOSGrabPath(mode, width))
	if mode == "osd" {
		out = append(out, dreamOSScreenshotPath(mode, width))
	}
	return out
}

func isPNG(body []byte) bool {
	return len(body) >= 8 && string(body[:8]) == "\x89PNG\r\n\x1a\n"
}

func isPicture(body []byte) bool {
	if len(body) >= 3 && body[0] == 0xFF && body[1] == 0xD8 && body[2] == 0xFF {
		return true
	}
	return isPNG(body)
}

func grabOnce(ctx context.Context, web deviceWeb, st *grabState, mode string, width int) ([]byte, *grabError) {
	all := grabAddresses(mode, width, web.kind)
	st.mu.Lock()
	if st.kind != web.kind {
		st.kind, st.found = web.kind, false
	}
	idx, found := st.idx, st.found
	st.mu.Unlock()
	order := []int{0}
	memoFn := "screen " + mode + " " + strconv.Itoa(width)
	commandFirst := false
	if web.kind == "dreamos" {
		order = make([]int, 0, len(all))
		name := legacyRecall(web.base, memoFn)
		if name == "command" || name == "dreamboxctl" {
			commandFirst = true
		}
		if name != "" && !commandFirst {
			for i, address := range all {
				if screenMemoName(address) == name {
					order = append(order, i)
					break
				}
			}
		}
		for i := range all {
			if len(order) == 0 || order[0] != i {
				order = append(order, i)
			}
		}
	} else if found && idx < len(all) {
		order = []int{idx}
	}

	var lastMsg string
	var pluginNote string
	var commandFailure string
	pluginBusy := false
	commandAttempted := false
	if web.kind == "dreamos" && commandFirst {
		commandAttempted = true
		body, err := captureDreamOSWithCommand(ctx, web, mode, width)
		if err == nil {
			legacyRemember(web.base, memoFn, "command")
			st.mu.Lock()
			st.found = false
			st.mu.Unlock()
			return body, nil
		}
		commandFailure = cleanText(err.Error(), 240)
		legacyForget(web.base, memoFn)
		devLog.Warn("DreamOS screenshot command fallback failed", "base", web.base, "error", err)
	}

	for _, i := range order {
		if pluginBusy && strings.HasPrefix(all[i], "/freezeframe") {
			continue
		}
		actx, acancel := ctx, context.CancelFunc(func() {})
		if web.kind == "dreamos" {
			timeout := screenAddressTimeout(all[i])
			if deadline, ok := ctx.Deadline(); ok {
				reserve := 3 * time.Second
				if !commandAttempted {
					reserve += dreamOSCaptureCommandTimeout + dreamOSCaptureFTPTimeout + dreamOSCaptureCleanupTimeout
				}
				remaining := time.Until(deadline) - reserve
				if remaining <= 0 {
					break
				}
				if timeout > remaining {
					timeout = remaining
				}
			}
			actx, acancel = context.WithTimeout(ctx, timeout)
		}
		began := time.Now()
		resp, err := web.get(actx, all[i])
		if err != nil {
			acancel()
			if web.kind == "dreamos" && ctx.Err() == nil {
				devLog.Warn("DreamOS screenshot address failed", "base", web.base, "path", pathOnly(all[i]), "ms", time.Since(began).Milliseconds(), "error", err)
				lastMsg = web.unreachable(err)
				if strings.HasPrefix(all[i], "/freezeframe") && errors.Is(err, context.DeadlineExceeded) {
					pluginBusy = true
					pluginNote = "The Freeze Frame plug-in did not finish in time and may still be running."
				}
				continue
			}
			msg := web.unreachable(err)
			if errors.Is(err, context.DeadlineExceeded) {
				st.fail(msg)
			}
			return nil, &grabError{"web_unreachable", msg}
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxScreenBytes+1))
		resp.Body.Close()
		acancel()
		missing := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed
		switch {
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return nil, &grabError{"web_auth", "The receiver's web interface rejected the saved user name or password."}
		case missing:
			lastMsg = "This receiver has no screenshot address (grab)."
			if web.kind == "dreamos" {
				legacyForget(web.base, memoFn)
			}
			if found {
				st.mu.Lock()
				st.found = false
				st.mu.Unlock()
			}
			continue
		case resp.StatusCode != http.StatusOK:
			lastMsg = fmt.Sprintf("The receiver's screenshot address failed (HTTP %d).", resp.StatusCode)
			devLog.Warn("screenshot address refused", "base", web.base, "path", pathOnly(all[i]), "status", resp.StatusCode)
			if web.kind == "dreamos" {
				continue
			}
		case rerr != nil || len(body) > maxScreenBytes:
			lastMsg = "The receiver sent an unusable picture."
			if web.kind == "dreamos" {
				continue
			}
		case !isPicture(body):
			kind, evidence := classifyScreenReply(body)
			devLog.Warn("screenshot address returned no picture", "base", web.base, "path", pathOnly(all[i]),
				"status", resp.StatusCode, "kind", kind, "type", resp.Header.Get("Content-Type"),
				"bytes", len(body), "ms", time.Since(began).Milliseconds(), "reply", evidence)
			lastMsg = screenKindMessage(kind)
			if kind == screenReplyBusy && strings.HasPrefix(all[i], "/freezeframe") {
				pluginBusy = true
				pluginNote = screenKindMessage(kind)
			}
			if web.kind == "dreamos" {
				continue
			}
		default:
			st.mu.Lock()
			st.found, st.idx = true, i
			st.mu.Unlock()
			if web.kind == "dreamos" {
				legacyRemember(web.base, memoFn, screenMemoName(all[i]))
			}
			return body, nil
		}
		break
	}
	if web.kind == "dreamos" && !commandAttempted {
		commandAttempted = true
		body, err := captureDreamOSWithCommand(ctx, web, mode, width)
		if err == nil {
			legacyRemember(web.base, memoFn, "command")
			st.mu.Lock()
			st.found = false
			st.mu.Unlock()
			return body, nil
		}
		commandFailure = cleanText(err.Error(), 240)
		legacyForget(web.base, memoFn)
		devLog.Warn("DreamOS screenshot command fallback failed", "base", web.base, "error", err)
	}
	if web.kind == "dreamos" {
		logScreenVideo(web)
		if lastMsg == "" {
			lastMsg = "The receiver could not return a picture through OpenWebif or the DreamOS capture tools."
		}
		if commandFailure != "" {
			lastMsg += " Direct capture failed: " + commandFailure
		}
	}
	if pluginNote != "" && pluginNote != lastMsg {
		lastMsg = pluginNote + " " + lastMsg
	}
	st.fail(lastMsg)
	return nil, &grabError{"web_error", lastMsg}
}

var screenWidths = map[int]bool{320: true, 480: true, 640: true, 720: true, 960: true, 1280: true, 1920: true, 3840: true}

func (s *Server) deviceScreen(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.app.Profiles.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "device profile not found")
		return
	}
	if !profile.Enabled {
		writeError(w, http.StatusConflict, "device profile is disabled")
		return
	}
	mode := r.URL.Query().Get("mode")
	switch mode {
	case "all", "video", "osd":
	case "":
		mode = "all"
	default:
		writeError(w, http.StatusBadRequest, "mode must be all, video or osd")
		return
	}
	width := 720
	if raw := r.URL.Query().Get("width"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || !screenWidths[n] {
			writeError(w, http.StatusBadRequest, "width must be 320, 480, 640, 720, 960, 1280, 1920 or 3840")
			return
		}
		width = n
	}
	web := newDeviceWeb(profile, grabTimeout)
	body, took, gerr := fetchGrab(r.Context(), web, mode, width, r.URL.Query().Get("fresh") == "1")
	if gerr != nil {
		if r.Context().Err() != nil {
			return
		}
		status := http.StatusBadGateway
		writeJSON(w, status, map[string]any{"error": gerr.msg, "code": gerr.code})
		return
	}
	ctype := "image/jpeg"
	if isPNG(body) {
		ctype = "image/png"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	if took > 0 {
		w.Header().Set("X-Receiver-Ms", strconv.FormatInt(took.Milliseconds(), 10))
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}
