package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// With nolastscanned=1 the DreamOS path must not even request the "Last Scanned" bouquet.
func TestLegacyServicesSkipLastScanned(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.FormValue("sRef"))
		mu.Unlock()
		if r.FormValue("sRef") == legacyTVRoot {
			_, _ = w.Write([]byte(`<e2servicelist>
<e2service><e2servicereference>1:7:1:0:0:0:0:0:0:0:FROM BOUQUET "userbouquet.favourites.tv" ORDER BY bouquet</e2servicereference><e2servicename>Favourites</e2servicename></e2service>
<e2service><e2servicereference>1:7:1:0:0:0:0:0:0:0:FROM BOUQUET "userbouquet.LastScanned.tv" ORDER BY bouquet</e2servicereference><e2servicename>Last Scanned</e2servicename></e2service>
</e2servicelist>`))
			return
		}
		_, _ = w.Write([]byte(`<e2servicelist><e2service><e2servicereference>1:0:1:1:1:1:1:0:0:0:</e2servicereference><e2servicename>One</e2servicename></e2service></e2servicelist>`))
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client(), kind: "dreamos"}

	for _, tc := range []struct {
		query   string
		scanned bool
	}{{"type=tv", true}, {"type=tv&nolastscanned=1", false}} {
		asked = nil
		q, _ := url.ParseQuery(tc.query)
		if _, err := legacyServices(context.Background(), web, q); err != nil {
			t.Fatal(err)
		}
		got := false
		for _, a := range asked {
			if strings.Contains(a, "LastScanned") {
				got = true
			}
		}
		if got != tc.scanned {
			t.Fatalf("%s: requested Last Scanned = %v, want %v", tc.query, got, tc.scanned)
		}
	}
}

// A receiver without /web/getcurrent is asked once; later polls go straight to /web/about.
func TestLegacyCurrentRemembersAboutOnly(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/web/about" {
			_, _ = w.Write([]byte(`<e2abouts><e2about><e2service><e2servicereference>1:0:1:2:3:4:5:0:0:0:</e2servicereference><e2servicename>Two</e2servicename></e2service></e2about></e2abouts>`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client(), kind: "dreamos"}
	legacyForget(web.base, "current")
	for i := 0; i < 3; i++ {
		out, err := legacyCurrent(context.Background(), web, nil)
		if err != nil || !strings.Contains(string(out), "Two") {
			t.Fatalf("poll %d: %v %s", i, err, out)
		}
	}
	if hits["/web/getcurrent"] != 1 || hits["/web/about"] != 3 {
		t.Fatalf("requests = %v, want getcurrent once and about three times", hits)
	}
}

const recursiveReply = `<?xml version="1.0" encoding="UTF-8"?>
<e2servicelistrecursive>
	<e2bouquet>
		<e2servicereference>1:7:1:0:0:0:0:0:0:0:FROM BOUQUET "userbouquet.favourites.tv" ORDER BY bouquet</e2servicereference>
		<e2servicename>Favourites</e2servicename>
		<e2servicelist>
			<e2service><e2servicereference>1:0:1:1:1:1:1:0:0:0:</e2servicereference><e2servicename>One</e2servicename></e2service>
			<e2service><e2servicereference>1:64:0:0:0:0:0:0:0:0:</e2servicereference><e2servicename>---</e2servicename></e2service>
		</e2servicelist>
	</e2bouquet>
</e2servicelistrecursive>`

// A web interface with /web/getallservices answers in one request; one without it falls back
// to the bouquet-by-bouquet crawl and is remembered.
func TestLegacyServicesAtOnce(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/web/getallservices" {
			_, _ = w.Write([]byte(recursiveReply))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	web := deviceWeb{base: srv.URL, client: srv.Client(), kind: "dreamos"}
	out, err := legacyServices(context.Background(), web, url.Values{"type": {"tv"}})
	if err != nil || !strings.Contains(string(out), "Favourites") || !strings.Contains(string(out), `"pos":1`) {
		t.Fatalf("%v %s", err, out)
	}
	if hits["/web/getallservices"] != 1 || hits["/web/getservices"] != 0 {
		t.Fatalf("requests = %v", hits)
	}

	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/web/getallservices" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`<e2servicelist><e2service><e2servicereference>1:0:1:1:1:1:1:0:0:0:</e2servicereference><e2servicename>One</e2servicename></e2service></e2servicelist>`))
	}))
	defer old.Close()
	web = deviceWeb{base: old.URL, client: old.Client(), kind: "dreamos"}
	if _, err := legacyServices(context.Background(), web, url.Values{}); err != nil {
		t.Fatal(err)
	}
	if legacyRecall(web.base, "services-at-once") != "no" {
		t.Fatal("the missing /web/getallservices was not remembered")
	}
}
