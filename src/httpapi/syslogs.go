package httpapi

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	syslogViewCap     = 400000
	syslogDownloadCap = 2000000
	syslogListMax     = 200
)

var syslogFileRe = regexp.MustCompile(`^/(?:home/root/logs|media/[A-Za-z0-9._-]{1,32}(?:/logs)?|tmp|var/volatile/tmp)/(?:enigma2_crash_[A-Za-z0-9._-]{1,64}|Enigma2-[A-Za-z0-9._-]{1,64}|enigma2)\.log$`)

func syslogPathOK(p string) bool {
	return syslogFileRe.MatchString(p) && !strings.Contains(p, "..")
}

const syslogListCommand = `for d in /home/root/logs /media/* /media/*/logs /tmp /var/volatile/tmp; do for f in "$d"/enigma2_crash_*.log "$d"/Enigma2-*.log "$d"/enigma2.log; do [ -f "$f" ] || continue; M=$(stat -c %Y "$f" 2>/dev/null || echo 0); S=$(wc -c < "$f" 2>/dev/null || echo 0); echo "@@f|$M|$S|$f"; done; done; true`

type syslogFile struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func parseSyslogList(out string) []syslogFile {
	var files []syslogFile
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if !strings.HasPrefix(line, "@@f|") {
			continue
		}
		parts := strings.SplitN(strings.TrimPrefix(line, "@@f|"), "|", 3)
		if len(parts) != 3 {
			continue
		}
		path := strings.TrimSpace(parts[2])
		if !syslogPathOK(path) || seen[path] {
			continue
		}
		seen[path] = true
		mod, _ := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
		size, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		name := path[strings.LastIndex(path, "/")+1:]
		kind := "enigma2"
		if strings.HasPrefix(name, "enigma2_crash_") {
			kind = "crash"
		}
		files = append(files, syslogFile{Path: path, Name: name, Kind: kind, Size: size, Modified: mod})
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Modified > files[j].Modified })
	if len(files) > syslogListMax {
		files = files[:syslogListMax]
	}
	return files
}

func syslogReadCommand(source, file string, lines, limit int) string {
	n := strconv.Itoa(lines)
	capArg := strconv.Itoa(limit)
	switch source {
	case "dmesg":
		return `T=$(dmesg 2>/dev/null | wc -l); echo "@@meta size=0 lines=$T"; dmesg 2>/dev/null | tail -n ` + n + ` | tail -c ` + capArg + `; true`
	case "syslog":
		return `if [ -f /var/log/messages ]; then F=/var/log/messages; T=$(wc -l < $F); echo "@@meta size=0 lines=$T"; tail -n ` + n + ` $F | tail -c ` + capArg + `; ` +
			`elif command -v logread >/dev/null 2>&1; then T=$(logread 2>/dev/null | wc -l); echo "@@meta size=0 lines=$T"; logread 2>/dev/null | tail -n ` + n + ` | tail -c ` + capArg + `; ` +
			`elif command -v journalctl >/dev/null 2>&1; then T=$(journalctl --no-pager -q -n ` + strconv.Itoa(lines+1) + ` 2>/dev/null | wc -l); echo "@@meta size=0 lines=$T"; journalctl --no-pager -q -n ` + n + ` 2>/dev/null | tail -c ` + capArg + `; ` +
			`else echo "@@missing"; fi; true`
	}
	q := "'" + file + "'"
	return `if [ ! -f ` + q + ` ]; then echo "@@missing"; else S=$(wc -c < ` + q + `); T=$(wc -l < ` + q + `); echo "@@meta size=$S lines=$T"; tail -n ` + n + ` ` + q + ` | tail -c ` + capArg + `; fi; true`
}

type syslogResult struct {
	Text    string
	Size    int64
	Total   int
	Missing bool
}

var syslogMetaRe = regexp.MustCompile(`^@@meta size=\s*(\d+) lines=\s*(\d+)`)

func parseSyslogRead(out string) syslogResult {
	out = strings.ReplaceAll(out, "\r", "")
	line, rest, _ := strings.Cut(out, "\n")
	line = strings.TrimSpace(line)
	if line == "@@missing" {
		return syslogResult{Missing: true}
	}
	if m := syslogMetaRe.FindStringSubmatch(line); m != nil {
		size, _ := strconv.ParseInt(m[1], 10, 64)
		total, _ := strconv.Atoi(m[2])
		return syslogResult{Text: rest, Size: size, Total: total}
	}
	return syslogResult{Text: out}
}

func syslogCommandFor(r *http.Request, lines, limit int) (command, source, file string, ok bool) {
	q := r.URL.Query()
	source = q.Get("source")
	switch source {
	case "dmesg", "syslog":
	case "file":
		file = q.Get("path")
		if !syslogPathOK(file) {
			return "", "", "", false
		}
	default:
		return "", "", "", false
	}
	return syslogReadCommand(source, file, lines, limit), source, file, true
}

func (s *Server) syslogList(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	out, _, err := (shellRunner{profile}).run(ctx, 20*time.Second, syslogListCommand, 1<<20)
	if err != nil {
		telnetFailure(w, profile, err)
		return
	}
	files := parseSyslogList(out)
	if files == nil {
		files = []syslogFile{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

// syslogFetch runs the read command for the request and writes the error reply itself when it fails.
func (s *Server) syslogFetch(w http.ResponseWriter, r *http.Request, lines, limit int, wait, run time.Duration, maxOut int) (name, source, file string, res syslogResult, ok bool) {
	profile, ok := s.enabledProfile(w, r)
	if !ok {
		return
	}
	command, source, file, ok := syslogCommandFor(r, lines, limit)
	if !ok {
		writeError(w, http.StatusBadRequest, "Unknown log.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	out, _, err := (shellRunner{profile}).run(ctx, run, command, maxOut)
	if err != nil {
		telnetFailure(w, profile, err)
		return "", "", "", res, false
	}
	res = parseSyslogRead(out)
	if res.Missing {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "This log does not exist on the device.", "code": "no_log"})
		return "", "", "", res, false
	}
	return profile.Name, source, file, res, true
}

func (s *Server) syslogRead(w http.ResponseWriter, r *http.Request) {
	lines := 1000
	if n, err := strconv.Atoi(r.URL.Query().Get("lines")); err == nil && n >= 50 && n <= 5000 {
		lines = n
	}
	_, source, file, res, ok := s.syslogFetch(w, r, lines, syslogViewCap, 45*time.Second, 30*time.Second, 2<<20)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"source": source, "path": file, "text": res.Text, "size": res.Size, "total_lines": res.Total,
		"truncated": res.Total > lines || len(res.Text) >= syslogViewCap-1,
	})
}

func (s *Server) syslogDownload(w http.ResponseWriter, r *http.Request) {
	device, source, file, res, ok := s.syslogFetch(w, r, 200000, syslogDownloadCap, 90*time.Second, 80*time.Second, 6<<20)
	if !ok {
		return
	}
	label := source
	if file != "" {
		label = strings.TrimSuffix(file[strings.LastIndex(file, "/")+1:], ".log")
	}
	name := safeFileWord(device) + "-" + safeFileWord(label) + "-" + time.Now().Format("2006-01-02_15-04") + ".txt"
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(res.Text))
}
