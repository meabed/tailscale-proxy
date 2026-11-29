package core

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenedURL_projectOpenPage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".dcp.json"), []byte(`{"name": "elements", "open": "/dev/index.html"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"https://elements.localhost":                "https://elements.localhost/dev/index.html",
		"https://bigfoot.tail1234.ts.net/elements/": "https://bigfoot.tail1234.ts.net/elements/dev/index.html",
		"https://elements-bigfoot.example.com":      "https://elements-bigfoot.example.com/dev/index.html",
	} {
		if got := openedURL(in, dir); got != want {
			t.Errorf("openedURL(%q) = %q, want %q", in, got, want)
		}
	}
	for _, good := range []string{"/dev/index.html", "/", "/app/?tab=links"} {
		if _, err := (&rawProjectConfig{Open: good}).validate(); err != nil {
			t.Errorf("open %q: %v", good, err)
		}
	}
	if got := openedURL("https://web.localhost", t.TempDir()); got != "https://web.localhost" {
		t.Errorf("no open page: %q", got)
	}
	for _, bad := range []string{"dev/index.html", "//evil.example", "/a b", "/x&calc", "/x\"y", "/x;rm", "/x?a=1&b=2"} {
		raw := rawProjectConfig{Open: bad}
		if _, err := raw.validate(); err == nil || !strings.Contains(err.Error(), "open") {
			t.Errorf("open %q: %v, want an error", bad, err)
		}
	}
}

func TestDcpErrorHeader_marksOnlyDcpsOwnAnswers(t *testing.T) {
	// The app's own 404 (no page at /) still means the link works.
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) }))
	defer app.Close()
	resp, err := http.Get(app.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.Header.Get(dcpErrorHeader) != "" {
		t.Fatal("an app's 404 carries dcp's header")
	}
	// dcp's own answer when no app has the name carries it.
	rec := httptest.NewRecorder()
	writeNotFound(rec, httptest.NewRequest(http.MethodGet, "/", nil), nil, "nothing", "")
	if rec.Code != http.StatusNotFound || rec.Header().Get(dcpErrorHeader) != "no-app" {
		t.Fatalf("dcp's 404: %d %q", rec.Code, rec.Header().Get(dcpErrorHeader))
	}
}
