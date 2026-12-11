package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestChannelListIsCachedAndRefreshable(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"services":[]}`))
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client()}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if status, _, err := cachedServices(ctx, web, "/api/getallservices", false); err != nil || status != http.StatusOK {
			t.Fatalf("status %d err %v", status, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("receiver was asked %d times, want 1", hits.Load())
	}
	if _, _, err := cachedServices(ctx, web, "/api/getallservices", true); err != nil || hits.Load() != 2 {
		t.Fatalf("refresh should ask again (hits %d, err %v)", hits.Load(), err)
	}
}

func TestHeavyRequestWaitsAfterKeyPress(t *testing.T) {
	base := "http://key-quiet.test"
	noteKeyPress(base)
	began := time.Now()
	waitKeyQuiet(context.Background(), base)
	if time.Since(began) < 300*time.Millisecond {
		t.Fatal("did not pause after a key press")
	}
	began = time.Now()
	waitKeyQuiet(context.Background(), "http://never-pressed.test")
	if time.Since(began) > 50*time.Millisecond {
		t.Fatal("paused without a key press")
	}
}
