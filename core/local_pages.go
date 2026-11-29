package core

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// What the local HTTPS proxy answers itself: https://dcp.localhost (the
// dashboard and /api/status), a name nothing runs at (404), a name whose app does
// not answer (502), and every http://*.localhost request (308 to https). Browsers
// get HTML, every other client the same as plain text.

// Martian Mono (SIL Open Font License, assets/martian-mono-OFL.txt): the
// dashboard's addresses and commands, as on dev-code-proxy.com.
var (
	//go:embed assets/martian-mono.woff2
	martianMono []byte
	//go:embed assets/martian-mono-OFL.txt
	martianMonoLicense []byte
)

// dashboardName is the reserved name of the dashboard: https://dcp.localhost.
const dashboardName = "dcp"

const (
	dashboardURL = "https://" + dashboardName + "." + localTLD
	docsURL      = "https://dev-code-proxy.com/local-https"
)

// reservedNames are names `dcp run` refuses: the proxy answers them itself.
var reservedNames = map[string]string{
	dashboardName: dashboardURL + " is the dashboard of the running names",
	healthName:    "the proxy's own health check",
}

// runExample is how to start one kind of server under dcp: the shell form, so
// $PORT and $HOST expand when the command runs, not in the caller's shell.
type runExample struct {
	Stack   string `json:"stack"`
	Command string `json:"command"`        // "%s" is the name
	Note    string `json:"note,omitempty"` // why it needs no quotes: the app reads PORT itself
}

var runExamples = []runExample{
	{"Vite", `dcp run %s -- 'vite --port $PORT --host $HOST'`, ""},
	{"Next.js", `dcp run %s -- 'next dev -p $PORT -H $HOST'`, ""},
	{"FastAPI", `dcp run %s -- 'uvicorn main:app --reload --port $PORT --host $HOST'`, ""},
	{"Django", `dcp run %s -- 'python manage.py runserver $HOST:$PORT'`, ""},
	{"Flask", `dcp run %s -- 'flask run --port $PORT --host $HOST'`, ""},
	{"Rails", `dcp run %s -- 'bin/rails server -p $PORT -b $HOST'`, ""},
	{"PHP", `dcp run %s -- 'php -S $HOST:$PORT -t public'`, ""},
	{"Node", `dcp run %s -- node server.js`, "reads process.env.PORT"},
	{"Bun", `dcp run %s -- bun --hot src/index.ts`, "reads PORT"},
	{"Deno", `dcp run %s -- deno run -A --watch main.ts`, "reads PORT"},
	{"Go", `dcp run %s -- go run .`, "reads os.Getenv(\"PORT\")"},
	{"Any binary", `dcp run %s -- ./server`, "reads PORT and HOST"},
}

// examplesFor fills the examples in with name (or "<name>").
func examplesFor(name string) []runExample {
	if name == "" {
		name = "<name>"
	}
	out := make([]runExample, len(runExamples))
	for i, ex := range runExamples {
		out[i] = runExample{Stack: ex.Stack, Command: fmt.Sprintf(ex.Command, name), Note: ex.Note}
	}
	return out
}

// examplesText is the examples as aligned plain text, one per line.
func examplesText(name string) string {
	exs := examplesFor(name)
	width := 0
	for _, ex := range exs {
		if ex.Note != "" {
			width = max(width, len(ex.Command))
		}
	}
	var b strings.Builder
	for _, ex := range exs {
		line := fmt.Sprintf("  %-11s %s", ex.Stack, ex.Command)
		if ex.Note != "" {
			line = fmt.Sprintf("  %-11s %-*s  # %s", ex.Stack, width, ex.Command, ex.Note)
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

// wantsHTML reports whether the client is a browser (it asks for text/html).
func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// hostOnly is a request's host, lowercased, without its port or trailing dot.
func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.Trim(strings.ToLower(host), "[]"), ".")
}

// httpTarget is where http://host goes over https: the same URL for a
// .localhost name https answers, the dashboard for the bare localhost and the
// loopback addresses while it is on; "" when https would not answer.
func httpTarget(host, uri string, answers func(name string) bool, o localOptions) string {
	switch name, ok := strings.CutSuffix(host, "."+localTLD); {
	case host == localTLD || host == "127.0.0.1" || host == "::1":
		if o.Dashboard {
			return dashboardURL + uri
		}
	case ok && len(name) <= 200 && nameRe.MatchString(name) && answers(name):
		return "https://" + host + uri
	}
	return ""
}

// redirectHandler answers http:// on port 80 with what https answers: a
// .localhost name moves to https with 308 (a browser then shows the very same
// page). A name https does not answer (the catch-all off) gets no answer here
// either: the connection closes. A host outside .localhost gets a 404 that names
// nothing that runs, with the catch-all on: a site whose name was re-pointed at
// 127.0.0.1 (DNS rebinding) must not read what this machine serves.
func redirectHandler(answers func(name string) bool, opts func() localOptions) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := hostOnly(r.Host)
		o := opts()
		target := httpTarget(host, r.URL.RequestURI(), answers, o)
		if target == "" && !o.CatchAll {
			closeUnanswered(w)
			return
		}
		if target == "" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, "dcp: http://%s reached dcp's http port on this machine, but dcp serves only https://<name>.%s names\n", safeText(host), localTLD)
			return
		}
		w.Header().Set("Location", target)
		if wantsHTML(r) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusPermanentRedirect)
			_ = pageTemplates.ExecuteTemplate(w, "moved", target)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusPermanentRedirect)
		fmt.Fprintf(w, "dcp: http://%s is served over https: %s\n(curl -L follows the redirect)\n", safeText(host), target)
	})
}

// closeUnanswered drops the connection without a response, as a port nothing
// listens on would give none.
func closeUnanswered(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
			return
		}
	}
	w.WriteHeader(http.StatusMisdirectedRequest)
}

// ---------------------------------------------------------------- unknown names (404)

type notFoundPage struct {
	Name     string // the requested name, "" for the bare host
	URL      string
	Running  []localRoute
	Examples []runExample
	Docs     string
	Board    string
}

func newNotFoundPage(running []localRoute, name, board string) notFoundPage {
	p := notFoundPage{Name: name, Running: running, Examples: examplesFor(name), Docs: docsURL, Board: board}
	if name != "" {
		p.URL = localRoute{Name: name}.URL()
	}
	return p
}

// writeNotFound answers a name no run registered: what runs, and how to run an
// app under this name, for any stack.
func writeNotFound(w http.ResponseWriter, r *http.Request, running []localRoute, name, board string) {
	w.Header().Set(dcpErrorHeader, "no-app")
	p := newNotFoundPage(running, name, board)
	if wantsHTML(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_ = pageTemplates.ExecuteTemplate(w, "notfound", p)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	writeNotFoundText(w, p)
}

func writeNotFoundText(w io.Writer, p notFoundPage) {
	shown := p.Name
	if shown == "" {
		shown = "<name>"
	}
	if p.URL != "" {
		fmt.Fprintf(w, "dcp: nothing runs at %s\n\n", p.URL)
	}
	writeRunningText(w, p.Running)
	fmt.Fprintf(w, "\nServe an app at https://%s.%s:\n", shown, localTLD)
	fmt.Fprintf(w, "  just start it  dcp finds dev servers by itself and names each after its folder;\n")
	fmt.Fprintf(w, "                 to pick the name, put .dcp.json in the project: { \"name\": \"%s\" }\n", shown)
	fmt.Fprintf(w, "                 (or \"dcp\" in package.json / deno.json, [tool.dcp] in pyproject.toml,\n")
	fmt.Fprintf(w, "                 [package.metadata.dcp] in Cargo.toml, \"extra\".\"dcp\" in composer.json)\n")
	fmt.Fprintf(w, "  or through dcp dcp run %s -- '<command>' sets PORT and HOST for it:\n\n", shown)
	fmt.Fprint(w, examplesText(shown))
	fmt.Fprintf(w, "\nThe server must listen on $PORT and $HOST: dcp sets both. Quote a command that uses them,\nso they expand when it runs.\n")
	if p.Board != "" {
		fmt.Fprintf(w, "Dashboard: %s   ", p.Board)
	}
	fmt.Fprintf(w, "Docs: %s\n", p.Docs)
}

func writeRunningText(w io.Writer, routes []localRoute) {
	if len(routes) == 0 {
		fmt.Fprintln(w, "No apps are running.")
		return
	}
	fmt.Fprintln(w, "Running:")
	for _, rt := range routes {
		fmt.Fprintf(w, "  %s  →  127.0.0.1:%d  (%s)\n", rt.URL(), rt.Port, rt.Dir)
	}
}

// ---------------------------------------------------------------- an app that does not answer (502)

type badGatewayPage struct {
	Route   localRoute
	Err     string
	Example string
	Board   string
}

// writeBadGateway answers a registered name whose app refused or dropped the
// request: where it should be listening, and the likely reasons.
func writeBadGateway(w http.ResponseWriter, r *http.Request, rt localRoute, err error, board string) {
	w.Header().Set(dcpErrorHeader, "app-not-answering")
	p := badGatewayPage{Route: rt, Err: err.Error(), Example: fmt.Sprintf(runExamples[0].Command, rt.Name), Board: board}
	if wantsHTML(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_ = pageTemplates.ExecuteTemplate(w, "badgateway", p)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	fmt.Fprintf(w, "dcp: %s is registered but its app is not answering\n", rt.URL())
	fmt.Fprintf(w, "  expected on 127.0.0.1:%d (PORT=%d HOST=127.0.0.1), run by pid %d in %s\n", rt.Port, rt.Port, rt.PID, rt.Dir)
	fmt.Fprintf(w, "  %s\n\n", p.Err)
	fmt.Fprintln(w, "Likely:")
	fmt.Fprintln(w, "  - it is still starting: reload in a moment")
	fmt.Fprintf(w, "  - it does not listen on $PORT and $HOST: start it with them, e.g. %s\n", p.Example)
	fmt.Fprintln(w, "  - it stopped: see the terminal running dcp run")
	fmt.Fprint(w, "Events: dcp logs")
	if board != "" {
		fmt.Fprint(w, "   Dashboard: "+board)
	}
	fmt.Fprintln(w)
}

// ---------------------------------------------------------------- the dashboard

// linkView is one of an app's links online, for the page.
type linkView struct {
	Provider string
	L        *onlineLink
}

// appStatus is one running name, with its traffic since this proxy started.
type appStatus struct {
	Name     string        `json:"name"`
	URL      string        `json:"url"`
	Source   string        `json:"source"` // "run" (dcp run) or "found" (discovered)
	Runtime  string        `json:"runtime,omitempty"`
	Port     int           `json:"port"`
	PID      int           `json:"pid"`
	Dir      string        `json:"dir"`
	Started  time.Time     `json:"started,omitzero"`
	Uptime   string        `json:"-"`
	Requests uint64        `json:"requests"`
	Failed   uint64        `json:"failed"`
	S4xx     uint64        `json:"4xx"`
	S5xx     uint64        `json:"5xx"`
	P50ms    float64       `json:"p50ms"`
	P95ms    float64       `json:"p95ms"`
	Process  *ProcessStats `json:"process,omitempty"` // CPU and memory of PID and what it started (not on Windows)
	Exited   bool          `json:"exited,omitempty"`  // its process is gone; a found name stays listed a few scans, in case it restarts
	Links    appLinkSet    `json:"links"`             // its links online: Tailscale, Cloudflare
}

// proxyStatus is the proxy's health, as `dcp stats` and `dcp doctor` report it.
type proxyStatus struct {
	Version         string            `json:"version"`              // the release serving
	Supervisor      string            `json:"supervisor,omitempty"` // the boot service's own release
	Mode            string            `json:"mode"`                 // worker, builtin, standalone
	PID             int               `json:"pid"`
	Since           time.Time         `json:"since,omitzero"` // when the supervisor started
	UptimeSeconds   float64           `json:"uptimeSeconds"`  // this process
	Uptime          string            `json:"-"`
	Swaps           int               `json:"swaps"`
	Rollbacks       int               `json:"rollbacks"`
	Crashes         int               `json:"crashes"`
	SetAside        map[string]string `json:"setAside,omitempty"` // release → why
	Discovery       watchStatus       `json:"discovery"`          // the watcher: on/off, interval, range, problems (routes are in apps)
	CatchAll        bool              `json:"catchAll"`           // a name nothing serves gets a page (off: no answer)
	Sharing         shareStatus       `json:"sharing"`            // sharing online, per provider
	HTTPRedirect    bool              `json:"httpRedirect"`
	HTTPNote        string            `json:"httpNote,omitempty"`
	AutoUpdate      bool              `json:"autoUpdate"`
	UpdateCheckedAt time.Time         `json:"updateCheckedAt,omitzero"`
	UpdateChecked   string            `json:"-"`
	Latest          string            `json:"latest,omitempty"`
}

// dashboardStatus is https://dcp.localhost/api/status, and what the page shows.
type dashboardStatus struct {
	Proxy    proxyStatus  `json:"proxy"`
	Apps     []appStatus  `json:"apps"`
	Examples []runExample `json:"-"`
	Docs     string       `json:"docs"`
}

func newDashboardStatus(dir string, reg *localRegistry, w *localWatcher, m *proxyMetrics, cpu *cpuSampler) dashboardStatus {
	snap := m.snapshot()
	now := time.Now()
	st, _ := readProxyState(dir)
	ps := proxyStatus{
		Version: Version, Supervisor: st.Launcher, Mode: st.Mode, PID: os.Getpid(), Since: st.Started,
		UptimeSeconds: snap.Process.Uptime, Uptime: shortDuration(time.Duration(snap.Process.Uptime * float64(time.Second))),
		Swaps: st.Swaps, Rollbacks: st.Rollbacks, Crashes: st.Crashes, SetAside: loadBinState(dir).Bad,
		HTTPRedirect: st.HTTPPort > 0, HTTPNote: httpRedirectNote(st), AutoUpdate: autoUpdateEnabled(),
		Discovery: w.status(),
	}
	cfg, _, _, _ := LoadConfig()
	ps.CatchAll, ps.Sharing = cfg.LocalCatchAll, readShareStatus(dir)
	ps.Discovery.Routes = nil

	if ps.Mode == "" {
		ps.Mode = "standalone"
	}
	if us := loadUpdateState(dir); !us.CheckedAt.IsZero() {
		ps.UpdateCheckedAt, ps.UpdateChecked = us.CheckedAt, shortDuration(now.Sub(us.CheckedAt))+" ago"
		if latest := normalizeVer(us.Latest); latest != "" {
			if versionLess(latest, Version) {
				latest = normalizeVer(Version)
			}
			ps.Latest = latest
		}
	}
	ds := dashboardStatus{Proxy: ps, Apps: []appStatus{}, Examples: examplesFor(""), Docs: docsURL}
	routes := allRoutes(reg, w)
	links, _, _ := appLinks(dir, routes)
	pids := make([]int, len(routes))
	for i, rt := range routes {
		pids[i] = rt.PID
	}
	table := psTable()
	stats := cpu.stats(table, pids)
	for _, rt := range routes {
		a := appStatus{Name: rt.Name, URL: openedURL(rt.URL(), rt.Dir), Source: rt.Source, Runtime: rt.Runtime, Port: rt.Port, PID: rt.PID, Dir: rt.Dir}
		if fi, err := os.Stat(reg.file(rt.Name)); rt.Source == sourceRun && err == nil {
			a.Started, a.Uptime = fi.ModTime(), shortDuration(now.Sub(fi.ModTime()))
		}
		if _, ok := table[rt.PID]; table != nil && !ok {
			a.Exited, a.Uptime = true, ""
		}
		if st, ok := stats[rt.PID]; ok {
			a.Process = &st
			if a.Uptime == "" {
				a.Uptime = shortDuration(time.Duration(st.UpSeconds * float64(time.Second)))
			}
		}
		a.Links = links[rt.Port].opened(rt.Dir)
		if rs, ok := snap.Routes[rt.Name]; ok {
			a.Requests, a.Failed, a.S4xx, a.S5xx = rs.Requests, rs.Errors, rs.S4xx, rs.S5xx
			a.P50ms = float64(rs.percentile(0.50).Microseconds()) / 1000
			a.P95ms = float64(rs.percentile(0.95).Microseconds()) / 1000
		}
		ds.Apps = append(ds.Apps, a)
	}
	return ds
}

// httpRedirectNote says why http://*.localhost does not redirect, if it does not.
func httpRedirectNote(st proxyState) string {
	switch {
	case st.HTTPPort > 0:
		return ""
	case st.HTTPError != "":
		return "port 80 is taken (" + st.HTTPError + "); lsof -nP -iTCP:80 -sTCP:LISTEN shows which program"
	case st.Mode == "standalone":
		return "a dcp proxy started by hand serves https only"
	default:
		return "the boot service predates it; dcp service install adds it (sudo once)"
	}
}

func readProxyState(dir string) (proxyState, bool) {
	var st proxyState
	data, err := os.ReadFile(proxyStatePath(dir))
	if err != nil || json.Unmarshal(data, &st) != nil {
		return proxyState{}, false
	}
	return st, true
}

// dashboardHandler answers https://dcp.localhost: the page at /, the JSON at
// /api/status, its font, one app's stop (GET /api/apps/{name} says what a stop
// would end and how, POST /api/apps/{name}/stop ends it), and the Rescan and
// Restart proxy buttons (POST /api/reload, /api/restart: dcp reload and dcp
// restart). Only the dashboard's own page can POST from a browser: Go's
// cross-origin protection refuses a POST another site sends (Sec-Fetch-Site,
// Origin), and the JSON body a form cannot. A POST must also come from a
// process of this user (requestFromOwner), not from another account on the
// same machine.
func dashboardHandler(dir string, reg *localRegistry, lw *localWatcher, m *proxyMetrics) http.Handler {
	mux := http.NewServeMux()
	cpu := &cpuSampler{}
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, newDashboardStatus(dir, reg, lw, m, cpu))
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = pageTemplates.ExecuteTemplate(w, "dashboard", newDashboardStatus(dir, reg, lw, m, cpu))
	})
	mux.HandleFunc("GET /assets/martian-mono.woff2", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "font/woff2")
		w.Header().Set("Cache-Control", "public, max-age=604800")
		_, _ = w.Write(martianMono)
	})
	mux.HandleFunc("GET /assets/martian-mono-OFL.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(martianMonoLicense)
	})
	mux.HandleFunc("GET /api/apps/{name}", func(w http.ResponseWriter, r *http.Request) {
		t, code, err := dashboardTarget(dir, reg, lw, r.PathValue("name"), cpu)
		if err != nil {
			writeJSON(w, code, StopResult{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, newStopPlan(t))
	})
	mux.HandleFunc("POST /api/apps/{name}/stop", func(w http.ResponseWriter, r *http.Request) {
		if code, err := jsonPost(r); err != nil {
			writeJSON(w, code, StopResult{Error: err.Error()})
			return
		}
		var body struct {
			Force bool `json:"force"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, StopResult{Error: "the body is not JSON: " + err.Error()})
			return
		}
		if err := requestFromOwner(r); err != nil {
			writeJSON(w, http.StatusForbidden, StopResult{Error: err.Error()})
			return
		}
		t, code, err := dashboardTarget(dir, reg, lw, r.PathValue("name"), cpu)
		if err != nil {
			writeJSON(w, code, StopResult{Error: err.Error()})
			return
		}
		res := stopProcesses(t, body.Force)
		appLog().Info("app stopped from the dashboard", "name", t.Name, "pid", t.PID, "force", body.Force, "stopped", res.Stopped, "took", res.Took, "err", res.Error)
		if res.Stopped && t.Source == sourceFound {
			lw.forget(t.Name) // the list drops it now, not after the next scans
		}
		writeJSON(w, map[bool]int{true: http.StatusOK, false: http.StatusConflict}[res.Stopped], res)
	})
	// Rescan is dcp reload: the settings read again, dev servers and sharing looked at now.
	mux.HandleFunc("POST /api/reload", func(w http.ResponseWriter, r *http.Request) {
		if code, err := ownerPost(r); err != nil {
			writeJSON(w, code, actionResult{Error: err.Error(), Command: "dcp reload"})
			return
		}
		n, err := ReloadLocalProxy()
		if err != nil {
			writeJSON(w, http.StatusConflict, actionResult{Error: err.Error(), Command: "dcp reload"})
			return
		}
		writeJSON(w, http.StatusOK, actionResult{Message: "Rescanned: " + plural(n, "app") + " found"})
	})
	// Restart is dcp restart: a fresh copy takes over the ports. This process is
	// the one replaced, so the page hears 202 and watches /api/status for the new pid.
	mux.HandleFunc("POST /api/restart", func(w http.ResponseWriter, r *http.Request) {
		if code, err := ownerPost(r); err != nil {
			writeJSON(w, code, actionResult{Error: err.Error(), Command: "dcp restart"})
			return
		}
		done := make(chan error, 1)
		go func() {
			_, err := RestartLocalProxy()
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				writeJSON(w, http.StatusConflict, actionResult{Error: err.Error(), Command: "dcp restart"})
				return
			}
		case <-time.After(400 * time.Millisecond):
		}
		appLog().Info("proxy restart from the dashboard", "pid", os.Getpid())
		writeJSON(w, http.StatusAccepted, actionResult{Message: "Restarting: a fresh copy takes over, no request is dropped"})
	})
	return http.NewCrossOriginProtection().Handler(mux)
}

// actionResult is what a dashboard button gets back: what happened, or why not
// and the command that does it from a terminal.
type actionResult struct {
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
	Command string `json:"command,omitempty"`
}

// jsonPost refuses a POST that is not JSON: a form another site sends cannot be.
func jsonPost(r *http.Request) (int, error) {
	if mt, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(mt) != "application/json" {
		return http.StatusUnsupportedMediaType, errors.New(`send Content-Type: application/json and a body like {"force": false}`)
	}
	return 0, nil
}

// ownerPost is jsonPost from a process of this user.
func ownerPost(r *http.Request) (int, error) {
	if code, err := jsonPost(r); err != nil {
		return code, err
	}
	if err := requestFromOwner(r); err != nil {
		return http.StatusForbidden, err
	}
	return 0, nil
}

// dashboardTarget is the stop target of a name the proxy serves now, or the
// status code and reason it has none.
func dashboardTarget(dir string, reg *localRegistry, lw *localWatcher, name string, cpu *cpuSampler) (stopTarget, int, error) {
	for _, rt := range allRoutes(reg, lw) {
		if rt.Name != name {
			continue
		}
		t, err := targetOf(reg, rt, cpu)
		if err == nil {
			err = guardTarget(dir, t)
		}
		if err != nil {
			return t, http.StatusConflict, err
		}
		return t, http.StatusOK, nil
	}
	return stopTarget{}, http.StatusNotFound, fmt.Errorf("nothing runs at %s", localRoute{Name: name}.URL())
}

// stopPlan is what the dashboard shows before a stop: what it ends, the command
// each button runs, and the same commands for a terminal, for this OS.
type stopPlan struct {
	URL      string        `json:"url,omitempty"`
	Target   stopTarget    `json:"target"`
	Folder   string        `json:"folder,omitempty"`
	StopHere bool          `json:"stopHere"` // the dashboard can stop it (not on Windows: see requestFromOwner)
	How      string        `json:"how"`      // what Stop does, in words
	Runs     string        `json:"runs"`     // what Stop runs
	Force    string        `json:"force"`    // what Force stop runs
	Commands []stopCommand `json:"commands"`
}

func newStopPlan(t stopTarget) stopPlan {
	how := fmt.Sprintf("Stop sends SIGTERM, as Ctrl-C in its terminal would, and waits up to %s for it to exit.", stopGrace)
	if runtime.GOOS == "windows" {
		how = "On Windows the dashboard does not stop apps: it cannot tell whose program asks. Run one of these in a terminal; dcp stop asks it and the processes it started to close (taskkill /T)."
	}
	if t.Source == sourceRun {
		how += " It was started with dcp run, which passes the stop on to its app and ends with it."
	}
	p := stopPlan{Target: t, StopHere: runtime.GOOS != "windows", How: how, Runs: signalCommand(t, false), Force: signalCommand(t, true), Commands: stopCommands(t)}
	if t.Name != "" {
		p.URL = localRoute{Name: t.Name}.URL()
	}
	if t.Dir != "" {
		p.Folder = homeShort(t.Dir)
	}
	return p
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	out, _ := json.MarshalIndent(v, "", "  ")
	_, _ = w.Write(append(out, '\n'))
}

// shortDuration is 45s, 12m, 3h12m or 2d4h.
func shortDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}

// homeShort shows a folder under the home as ~/…
func homeShort(dir string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.Join("~", rel)
		}
	}
	return dir
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// pageTemplates are the HTML answers (assets/pages.html). html/template escapes every value.
var pageTemplates = template.Must(template.New("pages").Funcs(template.FuncMap{
	"home":      homeShort,
	"ms":        func(v float64) string { return fmtMs(v) },
	"keys":      sortedKeys,
	"hasPrefix": strings.HasPrefix,
	"contains":  strings.Contains,
	"join":      strings.Join,
	"clip":      clipText,
	"plural":    plural,
	"ago":       func(t time.Time) string { return shortDuration(time.Since(t)) + " ago" },
	"until":     func(t time.Time) string { return shortDuration(time.Until(t)) },
	"link":      func(provider string, l *onlineLink) linkView { return linkView{Provider: provider, L: l} },
	"title":     providerTitle,
	"state":     providerLook,
	"localOK": func(p proxyStatus) bool {
		return p.HTTPRedirect && len(p.Discovery.Problems) == 0 && len(p.SetAside) == 0
	},
	"shared": sharedApps,
}).Parse(pageHTML))

//go:embed assets/pages.html
var pageHTML string

// providerTitle is how pages name a provider: Tailscale, Cloudflare.
func providerTitle(name string) string {
	return map[string]string{providerTailscale: "Tailscale", providerCloudflare: "Cloudflare"}[name]
}

// providerLook is a provider at a glance: off, ok (online), bad (a problem to
// fix) or wait (starting).
func providerLook(p providerStatus) string {
	switch {
	case !p.On:
		return "off"
	case p.Online:
		return "ok"
	case p.Problem != "":
		return "bad"
	}
	return "wait"
}

// sharedApps counts the apps with a link online now through a provider.
func sharedApps(apps []appStatus, provider string) int {
	n := 0
	for _, a := range apps {
		l := a.Links.Tailscale
		if provider == providerCloudflare {
			l = a.Links.Cloudflare
		}
		if l != nil && l.Shared {
			n++
		}
	}
	return n
}

// clipText is s cut to n characters, with an ellipsis when it was longer.
func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
