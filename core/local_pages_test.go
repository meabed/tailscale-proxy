package core

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// everyOption is the local proxy with the dashboard, the catch-all and discovery on.
func everyOption() localOptions {
	return localOptions{Dashboard: true, CatchAll: true, Discover: true, RequestLog: "errors"}
}

func TestRedirectHandler_httpAnswersWhatHTTPSAnswers(t *testing.T) {
	h := redirectHandler(func(string) bool { return true }, everyOption)
	for _, tc := range []struct{ host, target, want string }{
		{"api.localhost", "/x?y=1", "https://api.localhost/x?y=1"},
		{"api.localhost:80", "/x?y=1", "https://api.localhost/x?y=1"},
		{"web.acme.localhost", "/", "https://web.acme.localhost/"},
		{"dcp.localhost", "/api/status", "https://dcp.localhost/api/status"}, // the reserved names too
		{"localhost", "/", "https://dcp.localhost/"},
		{"127.0.0.1", "/", "https://dcp.localhost/"},
		{"[::1]:80", "/", "https://dcp.localhost/"},
	} {
		for _, accept := range []string{"", "text/html"} {
			rec := get(h, tc.host, tc.target, accept)
			if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != tc.want {
				t.Errorf("%s%s (%q): %d %q, want 308 %q", tc.host, tc.target, accept, rec.Code, rec.Header().Get("Location"), tc.want)
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("%s: the body does not say where it went:\n%s", tc.host, rec.Body.String())
			}
		}
	}
	// A host outside .localhost (a name re-pointed at 127.0.0.1) learns nothing of what runs.
	rec := get(h, "rebound.example", "/", "text/html")
	if body := rec.Body.String(); rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" || !strings.Contains(body, "serves only https://<name>.localhost") || strings.Contains(body, "web") {
		t.Errorf("rebound.example: %d %q\n%s", rec.Code, rec.Header().Get("Location"), body)
	}
}

func TestLocalHandler_bareLocalhostOpensTheDashboard(t *testing.T) {
	h := newLocalHandler(t.TempDir(), testRegistry(t), nil, newProxyMetrics(), everyOption)
	rec := get(h, "localhost", "/", "text/html")
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != dashboardURL+"/" {
		t.Errorf("https://localhost: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestValidateName_reservedNames(t *testing.T) {
	for _, name := range []string{dashboardName, healthName} {
		err := validateName(name)
		if err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("validateName(%q) = %v, want reserved", name, err)
		}
	}
	if _, err := resolveRun([]string{"dcp", "--", "node", "server.js"}, t.TempDir(), func(string) string { return "" }); err == nil {
		t.Error("dcp run dcp was accepted")
	}
	if err := validateName("dcp.app"); err != nil {
		t.Errorf("dcp.app: %v", err)
	}
}

func get(h http.Handler, host, path, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Host = host
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestNotFound_textForClientsHTMLForBrowsers(t *testing.T) {
	reg := testRegistry(t)
	running(t, reg, localRoute{Name: "web", Port: 4100, PID: 1, Dir: "/src/<web>"})
	h := newLocalHandler(t.TempDir(), reg, nil, newProxyMetrics(), everyOption)

	text := get(h, "nope.localhost", "/", "")
	body := text.Body.String()
	for _, want := range []string{
		"dcp: nothing runs at https://nope.localhost",
		"https://web.localhost  →  127.0.0.1:4100",
		`put .dcp.json in the project: { "name": "nope" }`,
		"dcp run nope -- 'vite --port $PORT --host $HOST'",
		"dcp run nope -- 'uvicorn main:app --reload --port $PORT --host $HOST'",
		"listen on $PORT and $HOST",
		dashboardURL,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("plain 404 lacks %q:\n%s", want, body)
		}
	}
	if text.Code != 404 || !strings.HasPrefix(text.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("plain 404: %d %s", text.Code, text.Header().Get("Content-Type"))
	}

	page := get(h, "nope.localhost", "/", "text/html,application/xhtml+xml")
	html := page.Body.String()
	if page.Code != 404 || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Errorf("html 404: %d %s", page.Code, page.Header().Get("Content-Type"))
	}
	if !strings.Contains(html, "Nothing runs at") || !strings.Contains(html, `href="https://web.localhost"`) {
		t.Errorf("html 404 page:\n%s", html)
	}
	if strings.Contains(html, "<web>") || !strings.Contains(html, "&lt;web&gt;") {
		t.Error("a folder name reached the page unescaped")
	}
}

func TestBadGateway_namesTheExpectedPort(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	reg := testRegistry(t)
	running(t, reg, localRoute{Name: "gone", Port: port, PID: 7, Dir: "/src/gone"})
	h := newLocalHandler(t.TempDir(), reg, nil, newProxyMetrics(), everyOption)

	text := get(h, "gone.localhost", "/", "")
	if text.Code != 502 || !strings.Contains(text.Body.String(), "PORT=") || !strings.Contains(text.Body.String(), "dcp logs") {
		t.Errorf("plain 502: %d\n%s", text.Code, text.Body.String())
	}
	page := get(h, "gone.localhost", "/", "text/html")
	if page.Code != 502 || !strings.Contains(page.Body.String(), "is not answering") || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Errorf("html 502: %d\n%s", page.Code, page.Body.String())
	}
}

func TestDashboard_pageAndStatus(t *testing.T) {
	reg := testRegistry(t)
	running(t, reg, localRoute{Name: "api", Port: 4200, PID: 42, Dir: `/src/"><script>alert(1)</script>`})
	m := newProxyMetrics()
	m.record("api", 200, 0, 10, false)
	h := newLocalHandler(t.TempDir(), reg, nil, m, everyOption)

	page := get(h, "dcp.localhost", "/", "text/html")
	html := page.Body.String()
	if page.Code != 200 || !strings.Contains(html, "Local HTTPS names") || !strings.Contains(html, `href="https://api.localhost"`) {
		t.Fatalf("dashboard: %d\n%s", page.Code, html)
	}
	if strings.Contains(html, "<script>alert(1)") {
		t.Error("the dashboard printed a folder name unescaped")
	}

	rec := get(h, "dcp.localhost", "/api/status", "")
	var st dashboardStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("status JSON: %v\n%s", err, rec.Body.String())
	}
	if len(st.Apps) != 1 || st.Apps[0].Name != "api" || st.Apps[0].Requests != 1 || st.Apps[0].Port != 4200 || st.Proxy.Version == "" {
		t.Errorf("status = %+v", st)
	}

	req := httptest.NewRequest("POST", "/api/status", nil)
	req.Host = "dcp.localhost"
	post := httptest.NewRecorder()
	h.ServeHTTP(post, req)
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d, want 405", post.Code)
	}
}

func TestCommandArgv_oneQuotedCommandRunsInTheShell(t *testing.T) {
	if got := commandArgv([]string{"bun", "src/index.ts"}); strings.Join(got, " ") != "bun src/index.ts" {
		t.Errorf("several words: %q", got)
	}
	if got := commandArgv([]string{"vite"}); len(got) != 1 {
		t.Errorf("one word: %q", got)
	}
	for script, want := range map[string]string{
		"vite --port $PORT --host $HOST": "exec vite --port $PORT --host $HOST",
		"npm run build && npm start":     "npm run build && npm start",
		"FOO=1 node server.js":           "FOO=1 node server.js",
		"exit 3":                         "exit 3",
		"cd web; vite --port $PORT":      "cd web; vite --port $PORT",
	} {
		if got := execScript(script); got != want {
			t.Errorf("execScript(%q) = %q, want %q", script, got, want)
		}
	}
}

func TestDashboard_rescanRestartAndFont(t *testing.T) {
	isolate(t) // no local proxy runs here
	orig := requestFromOwner
	requestFromOwner = func(*http.Request) error { return nil }
	t.Cleanup(func() { requestFromOwner = orig })
	h := newLocalHandler(t.TempDir(), testRegistry(t), nil, newProxyMetrics(), everyOption)
	post := func(path, contentType string) (int, actionResult) {
		req := httptest.NewRequest("POST", path, strings.NewReader("{}"))
		req.Host = "dcp.localhost"
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var res actionResult
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		return rec.Code, res
	}
	if code, _ := post("/api/reload", "text/plain"); code != http.StatusUnsupportedMediaType {
		t.Errorf("a form-like POST: %d, want 415", code)
	}
	for path, command := range map[string]string{"/api/reload": "dcp reload", "/api/restart": "dcp restart"} {
		code, res := post(path, "application/json")
		if code != http.StatusConflict || !strings.Contains(res.Error, "not running") || res.Command != command {
			t.Errorf("%s with no proxy: %d %+v, want 409 with %q", path, code, res, command)
		}
	}
	font := get(h, "dcp.localhost", "/assets/martian-mono.woff2", "")
	if font.Code != 200 || font.Header().Get("Content-Type") != "font/woff2" || font.Body.Len() != len(martianMono) || len(martianMono) == 0 {
		t.Errorf("font: %d %q %d bytes", font.Code, font.Header().Get("Content-Type"), font.Body.Len())
	}
}
