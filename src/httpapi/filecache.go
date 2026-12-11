package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

type ifModifiedKey struct{}

// OpenWebif serves /file through twisted's static.File, which answers If-Modified-Since with a
// bodyless 304. A small file that is read every couple of seconds (the ECM details) is therefore
// fetched in full only when it changed. A 304 is trusted only for a file that was already at
// least two receiver-seconds old when it was read (Last-Modified has one-second resolution), and
// the file is read in full again every fileMaxSkips polls as a safety net.
const (
	fileMaxSkips   = 5
	fileSettleTime = 2 * time.Second
)

type fileStamp struct {
	mu       sync.Mutex
	body     []byte
	modified string
	skipped  int
}

var fileStamps sync.Map

func (d deviceWeb) getFileCached(ctx context.Context, file string, limit int64) (int, []byte, error) {
	path := d.fileAddress(file)
	if d.kind == "dreamos" {
		return d.getBounded(ctx, path, limit)
	}
	v, _ := fileStamps.LoadOrStore(d.base+"|"+file, &fileStamp{})
	e := v.(*fileStamp)
	e.mu.Lock()
	defer e.mu.Unlock()
	conditional := e.modified != "" && e.body != nil && e.skipped < fileMaxSkips
	reqCtx := ctx
	if conditional {
		reqCtx = context.WithValue(ctx, ifModifiedKey{}, e.modified)
	}
	resp, err := d.get(reqCtx, path)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && conditional {
		e.skipped++
		return http.StatusOK, e.body, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if int64(len(body)) > limit {
		return resp.StatusCode, nil, errors.New("the receiver's answer is too large")
	}
	e.skipped = 0
	e.body, e.modified = nil, ""
	if resp.StatusCode == http.StatusOK {
		e.body, e.modified = body, settledModified(resp.Header)
	}
	return resp.StatusCode, body, nil
}

func settledModified(h http.Header) string {
	modified := h.Get("Last-Modified")
	if modified == "" {
		return ""
	}
	changed, err := http.ParseTime(modified)
	if err != nil {
		return ""
	}
	now, err := http.ParseTime(h.Get("Date"))
	if err != nil || now.Sub(changed) < fileSettleTime {
		return ""
	}
	return modified
}
