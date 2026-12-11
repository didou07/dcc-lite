package updater

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	DefaultRepo   = "didou07/dcc-lite"
	checkEvery    = 6 * time.Hour
	retryBusyIn   = 10 * time.Minute
	firstCheckIn  = 30 * time.Second
	maxPackage    = 256 << 20
	maxBinary     = 512 << 20
	maxAPIPayload = 4 << 20
)

type Options struct {
	Repo    string // owner/name, default DefaultRepo
	Version string // running version, "dev" disables updating
	Variant string
	DataDir string // stores update.json and downloads
	Log     *slog.Logger
	// Activity reports what a restart would interrupt (open transfers, terminal tabs). It
	// only informs the person; it never blocks an update.
	Activity func() Activity
	// Drain runs just before the restart so running work can wind down gracefully.
	Drain func(ctx context.Context)

	// Overridable for tests.
	APIBase                      string
	ExecPath                     string
	Client                       *http.Client
	trustAll                     bool
	firstCheck, every, retryBusy time.Duration // zero = package defaults
}

// Activity counts the work a restart would interrupt.
type Activity struct {
	Transfers int `json:"transfers"`
	Terminals int `json:"terminals"`
}

type Status struct {
	Current    string    `json:"current"`
	Latest     string    `json:"latest,omitempty"`
	Available  bool      `json:"available"`
	Notify     bool      `json:"notify"`
	Supported  bool      `json:"supported"`
	Reason     string    `json:"reason,omitempty"`
	Busy       string    `json:"busy,omitempty"` // "checking", "installing" or "restarting"
	CheckedAt  time.Time `json:"checked_at,omitempty"`
	ReleaseURL string    `json:"release_url,omitempty"`
	Notes      string    `json:"notes,omitempty"`
	Error      string    `json:"error,omitempty"`
	Active     *Activity `json:"active,omitempty"` // what the restart will close; informational only
}

type Updater struct {
	opt     Options
	log     *slog.Logger
	client  *http.Client
	exe     string
	restart chan struct{}

	mu       sync.Mutex
	st       Status
	asset    asset
	sums     asset
	restarts sync.Once
}

type asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
}

type release struct {
	Tag        string  `json:"tag_name"`
	HTML       string  `json:"html_url"`
	Body       string  `json:"body"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []asset `json:"assets"`
}

func New(opt Options) *Updater {
	if opt.Repo == "" {
		opt.Repo = DefaultRepo
	}
	if opt.APIBase == "" {
		opt.APIBase = "https://api.github.com"
	}
	u := &Updater{opt: opt, log: opt.Log, restart: make(chan struct{})}
	if u.log == nil {
		u.log = slog.Default()
	}
	u.client = opt.Client
	if u.client == nil {
		u.client = &http.Client{Timeout: 15 * time.Minute}
	}
	u.exe = opt.ExecPath
	if u.exe == "" {
		if p, err := os.Executable(); err == nil {
			u.exe = p
		}
	}
	if real, err := filepath.EvalSymlinks(u.exe); err == nil {
		u.exe = real
	}
	u.st.Current = opt.Version
	u.st.Notify = u.loadNotify()
	u.st.Supported, u.st.Reason = u.supported()
	return u
}

func (u *Updater) ExecPath() string { return u.exe }

func (u *Updater) Restart() <-chan struct{} { return u.restart }

func (u *Updater) supported() (bool, string) {
	if _, ok := parseVersion(u.opt.Version); !ok {
		return false, "Development build; updates are disabled"
	}
	if u.exe == "" {
		return false, "Cannot locate the running program"
	}
	if !u.opt.trustAll && strings.HasPrefix(u.exe, os.TempDir()+string(os.PathSeparator)) {
		return false, "Running from a temporary folder; updates are disabled"
	}
	f, err := os.CreateTemp(filepath.Dir(u.exe), ".dcclite-write-test-*")
	if err != nil {
		return false, "The program folder is not writable; install updates manually"
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true, ""
}

func (u *Updater) Status() Status {
	u.mu.Lock()
	st := u.st
	u.mu.Unlock()
	if u.opt.Activity != nil {
		if a := u.opt.Activity(); a.Transfers > 0 || a.Terminals > 0 {
			st.Active = &a
		}
	}
	return st
}

func (u *Updater) DisableNotify() {
	u.mu.Lock()
	u.st.Notify = false
	u.mu.Unlock()
}

type prefs struct {
	Notify *bool `json:"notify,omitempty"`
	Auto   *bool `json:"auto,omitempty"`
}

func (u *Updater) prefsPath() string { return filepath.Join(u.opt.DataDir, "update.json") }

func (u *Updater) loadNotify() bool {
	data, err := os.ReadFile(u.prefsPath())
	if err != nil {
		return true // notices are on by default
	}
	var p prefs
	if json.Unmarshal(data, &p) != nil {
		return true
	}
	switch {
	case p.Notify != nil:
		return *p.Notify
	case p.Auto != nil:
		return *p.Auto
	}
	return true
}

func (u *Updater) SetNotify(notify bool) error {
	data, _ := json.Marshal(prefs{Notify: &notify})
	if err := os.MkdirAll(u.opt.DataDir, 0o700); err != nil {
		return err
	}
	tmp := u.prefsPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, u.prefsPath()); err != nil {
		return err
	}
	u.mu.Lock()
	u.st.Notify = notify
	u.mu.Unlock()
	return nil
}

func (u *Updater) assetName() string {
	return fmt.Sprintf("DCC-Lite-%s-%s-%s.zip", "%s", runtime.GOOS, runtime.GOARCH)
}

func (u *Updater) trusted(raw string) bool {
	if u.opt.trustAll {
		return true
	}
	p, err := url.Parse(raw)
	return err == nil && p.Scheme == "https" && p.Host == "github.com" &&
		strings.HasPrefix(p.Path, "/"+u.opt.Repo+"/releases/download/")
}

var errBusy = errors.New("another update operation is running")

func (u *Updater) begin(kind string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.st.Busy != "" {
		return errBusy
	}
	u.st.Busy = kind
	return nil
}

func (u *Updater) end(err error) {
	u.mu.Lock()
	u.st.Busy = ""
	if err != nil {
		u.st.Error = err.Error()
	} else {
		u.st.Error = ""
	}
	u.mu.Unlock()
}

// Check asks GitHub for the latest stable release.
func (u *Updater) Check(ctx context.Context) (Status, error) {
	if err := u.begin("checking"); err != nil {
		return u.Status(), err
	}
	err := u.check(ctx)
	u.end(err)
	return u.Status(), err
}

func (u *Updater) check(ctx context.Context) error {
	u.mu.Lock()
	supported := u.st.Supported
	u.mu.Unlock()
	if !supported {
		return errors.New(u.Status().Reason)
	}
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", u.opt.APIBase, u.opt.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "DCCLite/"+u.opt.Version)
	resp, err := u.client.Do(req)
	if err != nil {
		return fmt.Errorf("check for updates: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errors.New("no published release found")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("check for updates: GitHub answered %s", resp.Status)
	}
	var rel release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAPIPayload)).Decode(&rel); err != nil {
		return fmt.Errorf("check for updates: %w", err)
	}
	latest := strings.TrimPrefix(rel.Tag, "v")
	if _, ok := parseVersion(latest); !ok || rel.Draft || rel.Prerelease {
		return fmt.Errorf("latest release %q is not a stable version", rel.Tag)
	}
	st := Status{CheckedAt: time.Now().UTC(), Latest: latest, ReleaseURL: rel.HTML, Notes: truncate(rel.Body, 4000)}
	var pkg, sums asset
	if newer(latest, u.opt.Version) {
		want := fmt.Sprintf(u.assetName(), latest)
		for _, a := range rel.Assets {
			switch a.Name {
			case want:
				pkg = a
			case "SHA256SUMS.txt":
				sums = a
			}
		}
		if pkg.Name == "" || sums.Name == "" {
			u.mu.Lock()
			u.st.CheckedAt, u.st.Latest, u.st.Available = st.CheckedAt, latest, false
			u.mu.Unlock()
			return fmt.Errorf("release v%s has no %s package or checksum file", latest, want)
		}
		st.Available = true
	}
	u.mu.Lock()
	u.st.CheckedAt, u.st.Latest, u.st.Available = st.CheckedAt, st.Latest, st.Available
	u.st.ReleaseURL, u.st.Notes = st.ReleaseURL, st.Notes
	u.asset, u.sums = pkg, sums
	u.mu.Unlock()
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// drainTimeout is how long running work may finish before the restart goes ahead anyway.
const drainTimeout = 20 * time.Second

// Install downloads, verifies and swaps in the new program, then asks for a restart.
// Running transfers and open terminal tabs never block it: they get a short chance to
// finish and are closed by the restart.
func (u *Updater) Install(ctx context.Context) error {
	if err := u.begin("installing"); err != nil {
		return err
	}
	err := u.install(ctx)
	if err != nil {
		u.end(err)
		return err
	}
	u.mu.Lock()
	u.st.Busy, u.st.Error, u.st.Available = "restarting", "", false
	u.mu.Unlock()
	u.restarts.Do(func() { close(u.restart) })
	return nil
}

func (u *Updater) install(ctx context.Context) error {
	u.mu.Lock()
	pkg, sums, latest := u.asset, u.sums, u.st.Latest
	available, supported := u.st.Available, u.st.Supported
	u.mu.Unlock()
	if !supported {
		return errors.New(u.Status().Reason)
	}
	if !available || pkg.Name == "" {
		return errors.New("no update is available; check for updates first")
	}
	if !u.trusted(pkg.URL) || !u.trusted(sums.URL) {
		return errors.New("release assets are not hosted on the project's GitHub releases")
	}
	var want string
	var err error
	if err = retry(ctx, func() error {
		var e error
		want, e = u.fetchChecksum(ctx, sums.URL, pkg.Name)
		return e
	}); err != nil {
		return err
	}
	dir := filepath.Join(u.opt.DataDir, "updates")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	zipPath := filepath.Join(dir, pkg.Name)
	defer os.Remove(zipPath)
	if err := retry(ctx, func() error { return u.download(ctx, pkg.URL, zipPath, want) }); err != nil {
		return err
	}
	newExe := filepath.Join(filepath.Dir(u.exe), "."+filepath.Base(u.exe)+".new")
	defer os.Remove(newExe)
	if err := extractBinary(zipPath, newExe, u.opt.Variant); err != nil {
		return err
	}
	if err := verifyBinary(ctx, newExe, latest); err != nil {
		return err
	}
	if u.opt.Drain != nil {
		dctx, cancel := context.WithTimeout(ctx, drainTimeout)
		u.opt.Drain(dctx)
		cancel()
	}
	if err := swap(u.exe, newExe); err != nil {
		return fmt.Errorf("replace program: %w", err)
	}
	u.log.Info("update installed", "from", u.opt.Version, "to", latest, "next", "restart")
	return nil
}

// transient marks a failure worth another attempt (network trouble, a server hiccup).
type transient struct{ err error }

func (t transient) Error() string { return t.err.Error() }
func (t transient) Unwrap() error { return t.err }

// retry runs fn up to three times, pausing a little longer after each transient failure.
func retry(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = fn(); err == nil {
			return nil
		}
		var t transient
		if !errors.As(err, &t) || ctx.Err() != nil {
			return err
		}
		select {
		case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
		case <-ctx.Done():
			return err
		}
	}
	return err
}

func (u *Updater) fetchChecksum(ctx context.Context, rawURL, name string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "DCCLite/"+u.opt.Version)
	resp, err := u.client.Do(req)
	if err != nil {
		return "", transient{fmt.Errorf("download checksums: %w", err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		e := fmt.Errorf("download checksums: %s", resp.Status)
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			return "", transient{e}
		}
		return "", e
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	return findChecksum(string(data), name)
}

func findChecksum(text, name string) (string, error) {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./") == name {
			sum := strings.ToLower(fields[0])
			if len(sum) == 64 {
				if _, err := hex.DecodeString(sum); err == nil {
					return sum, nil
				}
			}
		}
	}
	return "", fmt.Errorf("no checksum listed for %s", name)
}

func (u *Updater) download(ctx context.Context, rawURL, dest, wantSum string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "DCCLite/"+u.opt.Version)
	resp, err := u.client.Do(req)
	if err != nil {
		return transient{fmt.Errorf("download update: %w", err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		e := fmt.Errorf("download update: %s", resp.Status)
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			return transient{e}
		}
		return e
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxPackage+1), make([]byte, 256<<10))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return transient{fmt.Errorf("download update: %w", err)}
	}
	if n > maxPackage {
		return errors.New("update package is unexpectedly large")
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSum {
		return errors.New("update package failed its SHA-256 check; it was not installed")
	}
	return nil
}

func binaryName(_ string) string {
	name := "DCCLite"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func extractBinary(zipPath, dest, variant string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open update package: %w", err)
	}
	defer zr.Close()
	exeName := binaryName(variant)
	var exe *zip.File
	for _, f := range zr.File {
		switch f.Name {
		case exeName:
			if exe != nil {
				return errors.New("update package has an unexpected layout")
			}
			exe = f
		case "README.txt":
		default:
			return errors.New("update package has an unexpected layout")
		}
	}
	if exe == nil || exe.UncompressedSize64 > maxBinary {
		return errors.New("update package has an unexpected layout")
	}
	rc, err := exe.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(rc, maxBinary+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxBinary {
		err = errors.New("update executable is unexpectedly large")
	}
	if err != nil {
		os.Remove(dest)
		return fmt.Errorf("extract update: %w", err)
	}
	return os.Chmod(dest, 0o755)
}

func verifyBinary(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return fmt.Errorf("new program does not start: %w", err)
	}
	if !strings.Contains(string(out), "DCC Lite "+version) {
		return fmt.Errorf("new program reports an unexpected version: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (u *Updater) CleanupOld() {
	if u.exe != "" {
		_ = os.Remove(u.exe + ".old")
	}
	_ = os.RemoveAll(filepath.Join(u.opt.DataDir, "updates"))
}

func (u *Updater) Run(ctx context.Context) {
	if ok, _ := u.supported(); !ok {
		return
	}
	first, every := firstCheckIn, checkEvery
	if u.opt.firstCheck > 0 {
		first = u.opt.firstCheck
	}
	if u.opt.every > 0 {
		every = u.opt.every
	}
	wait := first
	announced := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = every
		if !u.Status().Notify {
			continue
		}
		if _, err := u.Check(ctx); err != nil {
			u.log.Debug("update check failed", "error", err)
			continue
		}
		st := u.Status()
		if st.Available && st.Latest != announced {
			announced = st.Latest
			u.log.Info("new version available; install it from Software update when you are ready", "current", st.Current, "latest", st.Latest)
		}
	}
}
