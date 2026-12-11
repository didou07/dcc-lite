package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestOldSignalPathIsRememberedPerReceiver(t *testing.T) {
	var tuner, old atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/signal":
			old.Add(1)
			_, _ = w.Write([]byte(`{"snr":70}`))
		default:
			tuner.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client()}
	for i := 0; i < 4; i++ {
		status, m, err := getSignalMap(context.Background(), web)
		if err != nil || status != http.StatusOK || m["snr"] == nil {
			t.Fatalf("reading %d: status %d err %v", i, status, err)
		}
	}
	if tuner.Load() != 1 || old.Load() != 4 {
		t.Fatalf("tunersignal asked %d times, signal %d, want 1 and 4", tuner.Load(), old.Load())
	}
}
