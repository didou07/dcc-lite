package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSmallFileIsFetchedOnlyWhenItChanged(t *testing.T) {
	var full, conditional atomic.Int32
	modified := time.Now().Add(-time.Minute).UTC()
	content := "caid: 0x1234\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
		w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
		if r.Header.Get("If-Modified-Since") == modified.Format(http.TimeFormat) {
			conditional.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full.Add(1)
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client()}
	ctx := context.Background()
	read := func() string {
		status, body, err := web.getFileCached(ctx, "/tmp/ecm.info", 8192)
		if err != nil || status != http.StatusOK {
			t.Fatalf("status %d err %v", status, err)
		}
		return string(body)
	}
	for i := 0; i < 3; i++ {
		if got := read(); got != content {
			t.Fatalf("poll %d returned %q", i, got)
		}
	}
	if full.Load() != 1 || conditional.Load() != 2 {
		t.Fatalf("full %d conditional %d, want 1 and 2", full.Load(), conditional.Load())
	}
	modified, content = time.Now().Add(-30*time.Second).UTC(), "caid: 0x5678\n"
	if got := read(); got != content {
		t.Fatalf("changed file returned %q", got)
	}
	for i := 0; i < fileMaxSkips+1; i++ {
		read()
	}
	if full.Load() < 3 {
		t.Fatalf("the file was never re-read in full (full %d)", full.Load())
	}
}

func TestFreshlyWrittenFileIsNeverSkipped(t *testing.T) {
	var full atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UTC().Format(http.TimeFormat)
		w.Header().Set("Date", now)
		w.Header().Set("Last-Modified", now)
		if r.Header.Get("If-Modified-Since") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full.Add(1)
		_, _ = w.Write([]byte("x"))
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client()}
	for i := 0; i < 3; i++ {
		if _, _, err := web.getFileCached(context.Background(), "/tmp/ecm.info", 64); err != nil {
			t.Fatal(err)
		}
	}
	if full.Load() != 3 {
		t.Fatalf("a file changed within the last second was served from the cache (full %d)", full.Load())
	}
}

func TestDreamOSFileReadsStayUnconditional(t *testing.T) {
	var conditional atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-Modified-Since") != "" {
			conditional.Add(1)
		}
		w.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
		w.Header().Set("Last-Modified", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat))
		_, _ = w.Write([]byte("x"))
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client(), kind: "dreamos"}
	for i := 0; i < 3; i++ {
		_, _, _ = web.getFileCached(context.Background(), "/tmp/ecm.info", 64)
	}
	if conditional.Load() != 0 {
		t.Fatal("the DreamOS path sent a conditional request")
	}
}

func TestRemoteKeyIsRegisteredForHeavyRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result":true}`))
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client()}
	if _, ok := lastKeyPress.Load(web.base); ok {
		t.Fatal("key press registered before any key")
	}
	if _, _, err := web.pressRemote(context.Background(), "/api/remotecontrol?command=116"); err != nil {
		t.Fatal(err)
	}
	if _, ok := lastKeyPress.Load(web.base); !ok {
		t.Fatal("a remote key did not register as a key press")
	}
}

func TestExpiredListsAreDroppedFromTheCache(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"events":[]}`))
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client()}
	ctx := context.Background()
	if _, _, err := cachedServices(ctx, web, "/api/epgbouquet?time=1", false); err != nil {
		t.Fatal(err)
	}
	v, _ := channelCache.Load(web.base + "|/api/epgbouquet?time=1")
	old := v.(*channelCacheEntry)
	old.mu.Lock()
	old.at = time.Now().Add(-time.Hour)
	old.mu.Unlock()
	if _, _, err := cachedServices(ctx, web, "/api/epgbouquet?time=2", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := channelCache.Load(web.base + "|/api/epgbouquet?time=1"); ok {
		t.Fatal("an expired answer stayed in the cache")
	}
	if _, ok := channelCache.Load(web.base + "|/api/epgbouquet?time=2"); !ok {
		t.Fatal("the fresh answer was dropped")
	}
}
