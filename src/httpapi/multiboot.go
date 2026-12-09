package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type bootSlot struct {
	Slot    string `json:"slot"`
	Code    string `json:"code"`
	Label   string `json:"label"`
	Current bool   `json:"current"`
}

const (
	multibootGetPath = "/multiboot/get"
	multibootSetPath = "/multiboot/set"
	maxBootSlots     = 64
	maxBootText      = 120
)

var (
	// Receivers differ a lot: slots may be "1", "R" or "Recovery"; boot codes may be a whole
	// kernel command line. Anything printable is accepted: a slot can only be started when the
	// receiver itself lists it with the same code, and the values are URL-encoded when sent.
	bootSlotName = regexp.MustCompile(`^[0-9A-Za-z_.:-]{1,40}$`)
	bootCodeName = regexp.MustCompile(`^[^\x00-\x1f\x7f]{0,400}$`)
)

// flexText reads a JSON string, number or boolean as text (receivers are not consistent).
type flexText string

func (f *flexText) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case string:
		*f = flexText(x)
	case float64:
		*f = flexText(strconv.FormatFloat(x, 'f', -1, 64))
	case bool:
		*f = flexText(strconv.FormatBool(x))
	default:
		*f = ""
	}
	return nil
}

func (f flexText) truthy() bool {
	switch strings.ToLower(strings.TrimSpace(string(f))) {
	case "true", "1", "yes", "current":
		return true
	}
	return false
}

func parseBootSlots(body []byte) []bootSlot {
	var reply struct {
		MultiBoot bool `json:"multiboot"`
		Slots     []struct {
			Slot      flexText `json:"slot"`
			BootCode  flexText `json:"bootCode"`
			Label     flexText `json:"label"`
			ImageName flexText `json:"imagename"`
			Current   flexText `json:"current"`
		} `json:"slots"`
	}
	if json.Unmarshal(body, &reply) != nil || (!reply.MultiBoot && len(reply.Slots) == 0) {
		return nil
	}
	var slots []bootSlot
	for _, entry := range reply.Slots {
		slot, code := strings.TrimSpace(string(entry.Slot)), string(entry.BootCode)
		if !bootSlotName.MatchString(slot) || !bootCodeName.MatchString(code) {
			continue
		}
		label := strings.TrimSpace(string(entry.Label))
		if label == "" {
			label = slot
		}
		if name := strings.TrimSpace(string(entry.ImageName)); name != "" && name != "Unknown" && !strings.Contains(label, name) {
			label += ":" + name
		}
		label = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, label)
		if r := []rune(label); len(r) > maxBootText {
			label = string(r[:maxBootText])
		}
		slots = append(slots, bootSlot{Slot: slot, Code: code, Label: label, Current: entry.Current.truthy()})
		if len(slots) == maxBootSlots {
			break
		}
	}
	return slots
}

type httpStatusError int

func (e httpStatusError) Error() string {
	return "The web interface answered HTTP " + strconv.Itoa(int(e)) + "."
}

func fetchBootSlots(ctx context.Context, web deviceWeb) ([]bootSlot, error) {
	status, body, err := web.getBounded(ctx, multibootGetPath, 128<<10)
	switch {
	case err != nil:
		return nil, err
	case status == http.StatusNotFound:
		return nil, nil
	case status != http.StatusOK:
		return nil, httpStatusError(status)
	}
	return parseBootSlots(body), nil
}

func writeBootFailure(w http.ResponseWriter, web deviceWeb, err error) {
	if _, isStatus := err.(httpStatusError); isStatus {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "web_error"})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": web.unreachable(err), "code": "web_unreachable"})
}

func (s *Server) deviceMultiboot(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	web := newDeviceWeb(profile, 8*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	slots, err := fetchBootSlots(ctx, web)
	if err != nil {
		writeBootFailure(w, web, err)
		return
	}
	if slots == nil {
		slots = []bootSlot{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"supported": len(slots) > 0, "slots": slots})
}

type multibootRequest struct {
	Slot string `json:"slot"`
	Code string `json:"code"`
}

func (s *Server) deviceMultibootSet(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	var input multibootRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	slot, code := strings.TrimSpace(input.Slot), strings.TrimSpace(input.Code)
	if !bootSlotName.MatchString(slot) || !bootCodeName.MatchString(code) {
		writeError(w, http.StatusBadRequest, "unknown MultiBoot slot")
		return
	}
	web := newDeviceWeb(profile, 10*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	slots, err := fetchBootSlots(ctx, web)
	if err != nil {
		writeBootFailure(w, web, err)
		return
	}
	var target *bootSlot
	for i := range slots {
		if slots[i].Slot == slot && slots[i].Code == code {
			target = &slots[i]
		}
	}
	switch {
	case target == nil:
		writeError(w, http.StatusUnprocessableEntity, "the receiver does not list that MultiBoot slot")
		return
	case target.Current:
		writeError(w, http.StatusConflict, "that slot is already running")
		return
	}
	query := url.Values{}
	query.Set("slot", slot)
	query.Set("bootcode", code)
	status, body, err := web.press(ctx, multibootSetPath+"?"+query.Encode())
	if err != nil {

		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if writeWebFailure(w, web, status, body, nil) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
