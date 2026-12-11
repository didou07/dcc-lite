package httpapi

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/didou07/dcc-lite/src/config"
	"github.com/didou07/dcc-lite/src/logx"
)

var devLog = logx.For("device")

type deviceWeb struct {
	base       string
	host       string
	port       int
	ftpPort    int
	telnetPort int
	user       string
	pass       string
	client     *http.Client
	kind       string
}

func newDeviceWeb(profile config.Profile, timeout time.Duration) deviceWeb {
	scheme := "http"
	if profile.Scheme == "https" {
		scheme = "https"
	}
	port := profile.EffectiveWebPort()
	user := strings.TrimSpace(profile.Username)
	if user == "" {
		user = config.DefaultUsername
	}
	insecure := scheme == "https" && profile.InsecureTLS
	client := &http.Client{
		Timeout:       timeout,
		Jar:           sharedJar(scheme+"://"+net.JoinHostPort(strings.Trim(profile.Host, "[]"), strconv.Itoa(port)), user, profile.Password),
		Transport:     sharedTransport(scheme+"://"+net.JoinHostPort(strings.Trim(profile.Host, "[]"), strconv.Itoa(port)), insecure),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return deviceWeb{
		base:       scheme + "://" + net.JoinHostPort(strings.Trim(profile.Host, "[]"), strconv.Itoa(port)),
		host:       strings.Trim(profile.Host, "[]"),
		port:       port,
		ftpPort:    profile.EffectiveFTPPort(),
		telnetPort: profile.EffectiveTelnetPort(),
		user:       user,
		pass:       profile.Password,
		client:     client,
		kind:       profile.EffectiveWebKind(),
	}
}

const maxWebRequestsPerDevice = 2

// deviceJars keeps the receiver's session cookie. OpenWebif opens a new server-side session
// for every request that arrives without its cookie and, with a password set, re-checks the
// (deliberately slow) password hash each time. Sending the cookie back lets it skip that work
// and stops thousands of throw-away sessions piling up on a small receiver.
var deviceJars sync.Map

func sharedJar(base, user, pass string) http.CookieJar {
	key := base + "|" + user + "|" + pass
	if v, ok := deviceJars.Load(key); ok {
		return v.(http.CookieJar)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil
	}
	actual, _ := deviceJars.LoadOrStore(key, jar)
	return actual.(http.CookieJar)
}

// deviceTransports keeps one connection pool per receiver so that keep-alive (and TLS
// sessions) are reused between requests instead of being rebuilt for every key press
// or screenshot.
var deviceTransports sync.Map

func sharedTransport(base string, insecure bool) *http.Transport {
	key := base
	if insecure {
		key += "|insecure"
	}
	if v, ok := deviceTransports.Load(key); ok {
		return v.(*http.Transport)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = 8
	t.MaxIdleConnsPerHost = 4
	t.IdleConnTimeout = 60 * time.Second
	t.TLSHandshakeTimeout = 10 * time.Second
	t.DisableCompression = false
	t.ForceAttemptHTTP2 = false
	if insecure {
		t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, ClientSessionCache: tls.NewLRUClientSessionCache(8)}
	} else if strings.HasPrefix(base, "https://") {
		t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(8)}
	}
	actual, _ := deviceTransports.LoadOrStore(key, t)
	return actual.(*http.Transport)
}

var webSlots sync.Map

type keyPriorityKey struct{}

var prioritySlots sync.Map

func prioritySlotsFor(base string) chan struct{} {
	if slots, ok := prioritySlots.Load(base); ok {
		return slots.(chan struct{})
	}
	slots, _ := prioritySlots.LoadOrStore(base, make(chan struct{}, 1))
	return slots.(chan struct{})
}

func webSlotsFor(base string) chan struct{} {
	if slots, ok := webSlots.Load(base); ok {
		return slots.(chan struct{})
	}
	slots, _ := webSlots.LoadOrStore(base, make(chan struct{}, maxWebRequestsPerDevice))
	return slots.(chan struct{})
}

type slotBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *slotBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}

func (d deviceWeb) getOnce(ctx context.Context, pathAndQuery string) (*http.Response, error) {
	return d.sendOnce(ctx, http.MethodGet, pathAndQuery, "")
}

func (d deviceWeb) sendOnce(ctx context.Context, method, pathAndQuery, form string) (*http.Response, error) {
	var body io.Reader
	if form != "" {
		body = strings.NewReader(form)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.base+pathAndQuery, body)
	if err != nil {
		return nil, err
	}
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if since, _ := ctx.Value(ifModifiedKey{}).(string); since != "" && method == http.MethodGet {
		req.Header.Set("If-Modified-Since", since)
	}
	if d.pass != "" {
		req.SetBasicAuth(d.user, d.pass)
	}
	if err := webCooldownError(d.base); err != nil {
		return nil, err
	}
	slots := webSlotsFor(d.base)
	if ctx.Value(keyPriorityKey{}) != nil {
		slots = prioritySlotsFor(d.base)
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-slots }
	began := time.Now()
	resp, err := d.client.Do(req)
	if err != nil {
		release()
		webNoteFailure(d.base, err)
		devLog.Log(ctx, logx.LevelTrace, "device request failed", "base", d.base, "path", pathOnly(pathAndQuery), "kind", errKind(err), "error", err)
		return nil, err
	}
	webNoteSuccess(d.base)
	devLog.Log(ctx, logx.LevelTrace, "device request", "base", d.base, "path", pathOnly(pathAndQuery), "status", resp.StatusCode, "ms", time.Since(began).Milliseconds())
	resp.Body = &slotBody{ReadCloser: resp.Body, release: release}
	return resp, nil
}

type webFailure struct {
	until  time.Time
	err    error
	streak int
}

var webFailures sync.Map
var webFailuresMu sync.Mutex

func errKind(err error) string {
	if err == nil {
		return ""
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "http response to https client") || strings.Contains(lower, "first record does not look like a tls handshake"):
		return "plainhttp"
	case strings.Contains(lower, "refused"):
		return "refused"
	case strings.Contains(lower, "reset by peer") || strings.Contains(lower, "broken pipe") || strings.HasSuffix(lower, ": eof") || lower == "eof" || strings.Contains(lower, "unexpected eof"):
		return "reset"
	case strings.Contains(lower, "no route to host") || strings.Contains(lower, "network is unreachable") || strings.Contains(lower, "no such host"):
		return "noroute"
	case strings.Contains(lower, "deadline exceeded") || strings.Contains(lower, "timeout"):
		return "timeout"
	case strings.Contains(lower, "tls:") || strings.Contains(lower, "certificate") || strings.Contains(lower, "handshake"):
		return "tls"
	}
	return "other"
}

func pathOnly(pathAndQuery string) string {
	if i := strings.IndexByte(pathAndQuery, '?'); i >= 0 {
		return pathAndQuery[:i]
	}
	return pathAndQuery
}

func webNoteFailure(base string, err error) {
	kind := errKind(err)
	if kind != "refused" && kind != "reset" {
		return
	}
	webFailuresMu.Lock()
	defer webFailuresMu.Unlock()
	streak := 0
	if v, ok := webFailures.Load(base); ok {
		streak = v.(*webFailure).streak
	}
	streak++
	if streak == 1 {
		devLog.Warn("device web interface not answering", "base", base, "kind", kind, "error", err)
	} else if streak%10 == 0 {
		devLog.Warn("device web interface still not answering", "base", base, "kind", kind, "failures", streak)
	}
	pause := time.Duration(streak) * 3 * time.Second
	if pause > 15*time.Second {
		pause = 15 * time.Second
	}
	webFailures.Store(base, &webFailure{until: time.Now().Add(pause), err: err, streak: streak})
}

var webLastOK sync.Map

func webAnsweredRecently(base string) bool {
	v, ok := webLastOK.Load(base)
	return ok && time.Since(v.(time.Time)) < 30*time.Minute
}

func webNoteSuccess(base string) {
	webLastOK.Store(base, time.Now())
	webFailuresMu.Lock()
	if v, ok := webFailures.Load(base); ok {
		devLog.Info("device web interface is answering again", "base", base, "after_failures", v.(*webFailure).streak)
	}
	webFailures.Delete(base)
	webFailuresMu.Unlock()
}

func webCooldownError(base string) error {
	webFailuresMu.Lock()
	defer webFailuresMu.Unlock()
	if v, ok := webFailures.Load(base); ok {
		if f := v.(*webFailure); time.Now().Before(f.until) {
			return f.err
		}
	}
	return nil
}

type probeResult struct {
	at       time.Time
	telnet   bool
	ftp      bool
	webPorts []int
}

var probeCache sync.Map

func portOpen(host string, port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 1200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (d deviceWeb) probe() probeResult {
	host, _, _ := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(d.base, "http://"), "https://"))
	if v, ok := probeCache.Load(host); ok && time.Since(v.(probeResult).at) < 5*time.Second {
		return v.(probeResult)
	}
	res := probeResult{at: time.Now()}
	var wg sync.WaitGroup
	var mu sync.Mutex
	check := func(port int, set func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if portOpen(host, port) {
				mu.Lock()
				set()
				mu.Unlock()
			}
		}()
	}
	check(23, func() { res.telnet = true })
	check(21, func() { res.ftp = true })
	for _, port := range []int{80, 8080, 443} {
		if port != d.port {
			p := port
			check(p, func() { res.webPorts = append(res.webPorts, p) })
		}
	}
	wg.Wait()
	sort.Ints(res.webPorts)
	probeCache.Store(host, res)
	return res
}

func (d deviceWeb) unreachable(err error) string {
	var lacks *webUnsupportedError
	if errors.As(err, &lacks) {
		return "This receiver is set to DreamOS, which has no " + lacks.feature + "."
	}
	var bad *legacyBadReply
	if errors.As(err, &bad) {
		return "The receiver's DreamOS could not answer: " + bad.msg + "."
	}
	at := strings.TrimPrefix(strings.TrimPrefix(d.base, "http://"), "https://")
	switch errKind(err) {
	case "plainhttp":
		return "Port " + strconv.Itoa(d.port) + " speaks plain HTTP: untick the HTTPS box."
	case "tls":
		return "The secure connection to " + at + " failed. Check the web port and the HTTPS box."
	case "noroute":
		return "Cannot reach " + at + "."
	case "timeout":
		return "The receiver at " + at + " did not reply in time."
	case "refused", "reset":
		p := d.probe()
		if webAnsweredRecently(d.base) {
			if p.telnet || p.ftp {
				return "The receiver's web interface is restarting or not answering right now."
			}
			return "The receiver at " + at + " is restarting, switched off or not answering."
		}
		if len(p.webPorts) > 0 {
			return "Nothing answers on port " + strconv.Itoa(d.port) + ", but the web interface seems to be on port " + strconv.Itoa(p.webPorts[0]) + ". Change the web port."
		}
		if p.telnet || p.ftp {
			if errKind(err) == "reset" {
				return "The web interface is busy or restarting."
			}
			return "The web interface is not answering."
		}
		return "The receiver at " + at + " is not answering."
	}
	return "The receiver's web interface at " + at + " did not answer. Check the web port and the HTTPS box."
}
