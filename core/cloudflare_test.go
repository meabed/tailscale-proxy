package core

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCloudflare is the slice of the Cloudflare API the share uses.
type fakeCloudflare struct {
	mu      sync.Mutex
	token   string            // the token it accepts (or the key, with email "me@x")
	tunnels map[string]string // id → name
	records map[string]cfRecord
	patches int
	ingress string
	n       int
}

func newFakeCloudflare(t *testing.T, token string) *fakeCloudflare {
	f := &fakeCloudflare{token: token, tunnels: map[string]string{}, records: map[string]cfRecord{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	saved := cloudflareAPI
	cloudflareAPI = srv.URL
	t.Cleanup(func() { cloudflareAPI = saved })
	return f
}

func (f *fakeCloudflare) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, result any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": code < 300, "result": result, "errors": []map[string]string{{"message": http.StatusText(code)}}})
	}
	authed := r.Header.Get("Authorization") == "Bearer "+f.token || r.Header.Get("X-Auth-Key") == f.token && r.Header.Get("X-Auth-Email") == "me@x"
	if !authed {
		reply(403, nil)
		return
	}
	p, q := r.URL.Path, r.URL.Query()
	switch {
	case p == "/user/tokens/verify":
		reply(200, map[string]string{"status": "active"})
	case strings.HasPrefix(p, "/accounts/a1/cfd_tunnel/") && r.Method == http.MethodGet && !strings.Contains(strings.TrimPrefix(p, "/accounts/a1/cfd_tunnel/"), "/"):
		id := strings.TrimPrefix(p, "/accounts/a1/cfd_tunnel/")
		name, ok := f.tunnels[id]
		if !ok {
			reply(404, nil)
			return
		}
		reply(200, map[string]any{"id": id, "name": name, "status": "healthy", "connections": []map[string]string{{"colo_name": "iad08"}}})
	case p == "/zones":
		if q.Get("name") != "tag.ai" {
			reply(200, []any{})
			return
		}
		reply(200, []map[string]any{{"id": "z1", "name": "tag.ai", "status": "active", "account": map[string]string{"id": "a1", "name": "Acme"}}})
	case p == "/accounts/a1/cfd_tunnel" && r.Method == http.MethodGet:
		var out []map[string]string
		for id, name := range f.tunnels {
			if q.Get("name") == "" || q.Get("name") == name {
				out = append(out, map[string]string{"id": id, "name": name})
			}
		}
		reply(200, out)
	case p == "/accounts/a1/cfd_tunnel" && r.Method == http.MethodPost:
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.n++
		id := "t" + string(rune('0'+f.n))
		f.tunnels[id] = b["name"]
		reply(200, map[string]string{"id": id, "name": b["name"]})
	case strings.HasSuffix(p, "/token"):
		reply(200, "connector-token")
	case strings.HasSuffix(p, "/configurations"):
		b, _ := io.ReadAll(r.Body)
		f.ingress = string(b)
		reply(200, nil)
	case strings.HasPrefix(p, "/accounts/a1/cfd_tunnel/") && r.Method == http.MethodDelete:
		delete(f.tunnels, strings.Split(strings.TrimPrefix(p, "/accounts/a1/cfd_tunnel/"), "/")[0])
		reply(200, nil)
	case p == "/zones/z1/dns_records" && r.Method == http.MethodGet:
		var out []cfRecord
		for _, rec := range f.records {
			if (q.Get("content") == "" || rec.Content == q.Get("content")) && (q.Get("name") == "" || rec.Name == q.Get("name")) {
				out = append(out, rec)
			}
		}
		reply(200, out)
	case p == "/zones/z1/dns_records" && r.Method == http.MethodPost:
		var rec cfRecord
		_ = json.NewDecoder(r.Body).Decode(&rec)
		f.n++
		rec.ID = "r" + string(rune('0'+f.n))
		rec.CreatedOn = time.Now()
		f.records[rec.ID] = rec
		reply(200, rec)
	case strings.HasPrefix(p, "/zones/z1/dns_records/") && r.Method == http.MethodPatch:
		id := strings.TrimPrefix(p, "/zones/z1/dns_records/")
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		rec := f.records[id]
		if v, ok := b["content"].(string); ok {
			rec.Content = v
		}
		if v, ok := b["comment"].(string); ok {
			rec.Comment = v
		}
		f.patches++
		f.records[id] = rec
		reply(200, rec)
	case strings.HasPrefix(p, "/zones/z1/dns_records/") && r.Method == http.MethodDelete:
		delete(f.records, strings.TrimPrefix(p, "/zones/z1/dns_records/"))
		reply(200, nil)
	default:
		reply(404, nil)
	}
}

func (f *fakeCloudflare) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.records {
		out = append(out, r.Name)
	}
	return out
}

func TestCloudflareHostname(t *testing.T) {
	cfg := Config{CloudflareZone: "tag.ai", CloudflareHost: "{app}-{machine}"}
	if h, err := cloudflareHostname(cfg, "api.any-xyz", "bigfoot"); err != nil || h != "api-any-xyz-bigfoot.tag.ai" {
		t.Errorf("got %q, %v", h, err)
	}
	cfg.CloudflareHost = "{app}.{machine}"
	if h, _ := cloudflareHostname(cfg, "web", "bigfoot"); h != "web.bigfoot.tag.ai" {
		t.Errorf("two levels: %q", h)
	}
	cfg.CloudflareHost = "{app}_x"
	if _, err := cloudflareHostname(cfg, "web", "m"); err == nil {
		t.Error("a hostname with _ passed")
	}
}

var testApps = map[string]string{"web-box.tag.ai": "web", "api-box.tag.ai": "api.acme", "taken-box.tag.ai": "taken"}

func TestDcpComment(t *testing.T) {
	made := time.Date(2026, 11, 28, 23, 50, 0, 0, time.UTC)
	if got := dcpComment("box", "api.acme", made); got != "dcp box · api.acme · 2026-11-28 · dev-code-proxy.com" {
		t.Errorf("comment = %q", got)
	}
	if got := dcpComment("box", strings.Repeat("a", 120), made); len(got) > 100 {
		t.Errorf("a long app name: %d characters, want at most 100", len(got))
	}
	for _, r := range []cfRecord{{Comment: "dcp box"}, {Comment: "dcp box · web · 2026-11-28 · dev-code-proxy.com"}, {Content: "t1.cfargotunnel.com"}} {
		if !isDcpRecord(r, "box", "t1") {
			t.Errorf("%+v: not seen as dcp's", r)
		}
	}
	for _, r := range []cfRecord{{Comment: "dcp boxer · web"}, {Comment: "mine"}, {Content: "t2.cfargotunnel.com"}} {
		if isDcpRecord(r, "box", "t1") {
			t.Errorf("%+v: seen as dcp's", r)
		}
	}
}

func TestCloudflareSync_commentsRecordsOnce(t *testing.T) {
	f := newFakeCloudflare(t, "tok")
	cfg := Config{CloudflareZone: "tag.ai", CloudflareHost: "{app}-{machine}"}
	var c cloudflareShare
	ctx := context.Background()
	if err := c.sync(ctx, cfg, "box", "127.0.0.1:18444", cfAuth{Token: "tok"}, []string{"api-box.tag.ai"}, testApps); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.records {
		if !strings.HasPrefix(r.Comment, "dcp box · api.acme · ") {
			t.Fatalf("a new record's comment: %q", r.Comment)
		}
	}
	// A record from before (the old comment): its comment follows once, then no more calls.
	f.mu.Lock()
	for id, r := range f.records {
		r.Comment = "dcp box"
		f.records[id] = r
	}
	f.mu.Unlock()
	c.synced = time.Time{}
	for range 2 {
		if err := c.sync(ctx, cfg, "box", "127.0.0.1:18444", cfAuth{Token: "tok"}, []string{"api-box.tag.ai"}, testApps); err != nil {
			t.Fatal(err)
		}
	}
	if f.patches != 1 {
		t.Errorf("comment patches = %d, want 1", f.patches)
	}
}

func TestCleanCloudflare_removesOnlyThisMachinesLeftovers(t *testing.T) {
	f := newFakeCloudflare(t, "tok")
	old := machineName
	machineName = func() (string, error) { return "box.tail1234.ts.net", nil }
	t.Cleanup(func() { machineName = old })
	f.tunnels["t9"] = "dcp-box"
	f.records["a"] = cfRecord{ID: "a", Type: "CNAME", Name: "web-box.tag.ai", Content: "t9.cfargotunnel.com", Comment: "dcp box · web · 2026-11-01 · dev-code-proxy.com"}
	f.records["b"] = cfRecord{ID: "b", Type: "CNAME", Name: "old-box.tag.ai", Content: "t5.cfargotunnel.com", Comment: "dcp box"}     // a tunnel since deleted
	f.records["c"] = cfRecord{ID: "c", Type: "CNAME", Name: "web-other.tag.ai", Content: "t7.cfargotunnel.com", Comment: "dcp other"} // another machine's
	f.records["d"] = cfRecord{ID: "d", Type: "CNAME", Name: "www.tag.ai", Content: "example.com"}                                     // not dcp's
	ctx := context.Background()

	// The zone sharing now: the served link stays, and so does the tunnel.
	res, err := cleanCloudflare(ctx, cfAuth{Token: "tok"}, "tag.ai", "a1", []string{"web-box.tag.ai"})
	if err != nil || strings.Join(res.Records, ",") != "old-box.tag.ai" || res.Tunnel != "" || len(f.tunnels) != 1 {
		t.Fatalf("clean the current zone: %+v %v, tunnels %v", res, err, f.tunnels)
	}
	// A zone left behind in another account: every record of this machine, and its tunnel there.
	res, err = cleanCloudflare(ctx, cfAuth{Token: "tok"}, "tag.ai", "a2", nil)
	if err != nil || strings.Join(res.Records, ",") != "web-box.tag.ai" || res.Tunnel != "dcp-box" || len(f.tunnels) != 0 {
		t.Fatalf("clean an old zone: %+v %v, tunnels %v", res, err, f.tunnels)
	}
	if got := strings.Join(f.names(), ","); !strings.Contains(got, "web-other") || !strings.Contains(got, "www.tag.ai") {
		t.Errorf("records of others removed: %s", got)
	}
}

func TestCloudflareSync_tunnelIngressAndOnlyItsOwnRecords(t *testing.T) {
	f := newFakeCloudflare(t, "tok")
	f.records["other"] = cfRecord{ID: "other", Type: "CNAME", Name: "taken-box.tag.ai", Content: "elsewhere.example.com"}
	cfg := Config{CloudflareZone: "tag.ai", CloudflareHost: "{app}-{machine}"}
	var c cloudflareShare
	ctx := context.Background()
	if err := c.sync(ctx, cfg, "box", "127.0.0.1:18444", cfAuth{Token: "tok"}, []string{"web-box.tag.ai", "api-box.tag.ai"}, testApps); err != nil {
		t.Fatal(err)
	}
	if c.tunnel.Name != "dcp-box" || c.token != "connector-token" || !strings.Contains(f.ingress, "http://127.0.0.1:18444") {
		t.Fatalf("tunnel %+v token %q ingress %s", c.tunnel, c.token, f.ingress)
	}
	if got := f.names(); len(got) != 3 {
		t.Fatalf("records = %v", got)
	}
	// An app gone, one whose name someone else holds: dcp removes only its own.
	err := c.sync(ctx, cfg, "box", "127.0.0.1:18444", cfAuth{Token: "tok"}, []string{"web-box.tag.ai", "taken-box.tag.ai"}, testApps)
	if err == nil || !strings.Contains(err.Error(), "taken-box.tag.ai") {
		t.Errorf("a name dcp did not make: %v", err)
	}
	got := strings.Join(f.names(), ",")
	if strings.Contains(got, "api-box") || !strings.Contains(got, "taken-box") || !strings.Contains(got, "web-box") {
		t.Errorf("records = %s", got)
	}
	// Again: the same tunnel, nothing new, and few calls: the tunnel's status and the records.
	before, _ := cfCalls()
	if err := c.sync(ctx, cfg, "box", "127.0.0.1:18444", cfAuth{Token: "tok"}, []string{"web-box.tag.ai"}, testApps); err != nil || len(f.tunnels) != 1 {
		t.Errorf("second sync: %v, tunnels %v", err, f.tunnels)
	}
	if after, _ := cfCalls(); after-before != 2 || c.tunnel.Status != "healthy" || len(c.tunnel.colos()) != 1 {
		t.Errorf("a steady sync made %d calls (want 2); tunnel %+v", after-before, c.tunnel)
	}
	// The tunnel deleted in the dashboard: made again, the ingress and token with it.
	f.mu.Lock()
	f.tunnels = map[string]string{}
	f.mu.Unlock()
	if err := c.sync(ctx, cfg, "box", "127.0.0.1:18444", cfAuth{Token: "tok"}, []string{"web-box.tag.ai"}, testApps); err != nil || len(f.tunnels) != 1 || c.ingressAt == "" || c.token == "" {
		t.Errorf("after the tunnel was deleted: %v, tunnels %v", err, f.tunnels)
	}
}

func TestCloudflareAuth_tokenThenKeyAndEnvFile(t *testing.T) {
	f := newFakeCloudflare(t, "the-key")
	ctx := context.Background()
	if _, err := newCFClient(cfAuth{Token: "wrong"}).checkAccess(ctx, "tag.ai"); err == nil {
		t.Error("a refused token passed")
	} else if problem, fix, docs := cloudflareProblem(err, "tag.ai"); !strings.Contains(problem, "refused") || fix != tokenPage || docs != docsCloudflareToken {
		t.Errorf("problem %q fix %q docs %q", problem, fix, docs)
	}
	if z, err := newCFClient(cfAuth{Key: "the-key", Email: "me@x"}).checkAccess(ctx, "tag.ai"); err != nil || z.Account.ID != "a1" {
		t.Errorf("the Global API Key: %+v %v", z, err)
	}
	if _, err := newCFClient(cfAuth{Key: "the-key", Email: "me@x"}).checkAccess(ctx, "nope.ai"); err == nil {
		t.Error("an unknown zone passed")
	}
	_ = f

	env := filepath.Join(t.TempDir(), ".env")
	_ = os.WriteFile(env, []byte("# infra\nexport CLOUDFLARE_API_TOKEN=\"abc\"\nCLOUDFLARE_EMAIL=me@x # who\nCLOUDFLARE_API_KEY='k'\n"), 0o600)
	vals, err := readEnvFile(env)
	if err != nil {
		t.Fatal(err)
	}
	a := authFrom(func(k string) string { return vals[k] })
	if a.Token != "abc" || a.Key != "k" || a.Email != "me@x" || a.only("key").Token != "" {
		t.Errorf("env file = %+v", a)
	}
}

func TestSecrets_onlyTheUserReadsThem(t *testing.T) {
	dir := t.TempDir()
	if err := saveSecrets(dir, secrets{CloudflareToken: "abc"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(secretsPath(dir))
	if err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 { // Windows: the profile folder's ACL
		t.Errorf("secrets.json mode = %v, %v", fi.Mode().Perm(), err)
	}
	if loadSecrets(dir).CloudflareToken != "abc" {
		t.Error("the token did not round-trip")
	}
}

func TestCloudflarePurge_deletesTheTunnelAndItsRecords(t *testing.T) {
	f := newFakeCloudflare(t, "tok")
	withMachine(t, "box.tail.ts.net")
	cfg := Config{CloudflareZone: "tag.ai", CloudflareHost: "{app}-{machine}"}
	var c cloudflareShare
	if err := c.sync(context.Background(), cfg, "box", "127.0.0.1:1", cfAuth{Token: "tok"}, []string{"web-box.tag.ai"}, testApps); err != nil {
		t.Fatal(err)
	}
	n, err := purgeCloudflare(context.Background(), cfg, cfAuth{Token: "tok"})
	if err != nil || n != 1 || len(f.tunnels) != 0 || len(f.names()) != 0 {
		t.Errorf("purge: %d %v tunnels %v records %v", n, err, f.tunnels, f.names())
	}
}

func TestCloudflareHostHandler_routesByHostnameAndListsNothing(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app "+r.Host+" "+r.URL.Path+" xff="+r.Header.Get("X-Forwarded-For")+" ts="+r.Header.Get("Tailscale-User-Login"))
	}))
	t.Cleanup(up.Close)
	port := up.Listener.Addr().(*net.TCPAddr).Port
	var c cloudflareShare
	c.routes.Store("web-box.tag.ai", Service{Slug: "web", Port: port})
	h := c.hostHandler(false, newProxyMetrics())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "https://web-box.tag.ai/pricing", nil)
	req.RemoteAddr = "127.0.0.1:5555" // cloudflared, on this machine
	req.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	req.Header.Set("Tailscale-User-Login", "admin@example.com")
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "/pricing") || !strings.Contains(body, "localhost:") {
		t.Errorf("routed: %d %s", rec.Code, body)
	}
	if !strings.Contains(body, "xff=203.0.113.9") || strings.Contains(body, "127.0.0.1") || strings.Contains(body, "admin@example.com") {
		t.Errorf("an internet request passed as local, or with a Tailscale identity: %s", body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "https://other-box.tag.ai/", nil))
	if rec.Code != 404 || strings.Contains(rec.Body.String(), "web") {
		t.Errorf("unknown host: %d %s", rec.Code, rec.Body.String())
	}
}

func TestShareStatus_cloudflareCredentialsStateAndForget(t *testing.T) {
	home, _ := isolate(t)
	t.Setenv("CLOUDFLARE_API_TOKEN", "")
	t.Setenv("CLOUDFLARE_API_KEY", "")
	dir := filepath.Join(home, stateDirName)
	_ = os.MkdirAll(dir, 0o755)
	cfg := defaultConfig()
	cfg.Cloudflare, cfg.CloudflareZone = true, "tag.ai"
	_, _ = SaveConfig(cfg)

	cf := readShareStatus(dir).Cloudflare
	if cf.Credentials != "missing" || cf.Online || cf.Fix == "" || cf.Docs != docsCloudflareToken {
		t.Errorf("no credentials: %+v", cf)
	}

	_ = saveSecrets(dir, secrets{CloudflareKey: "k", CloudflareEmail: "me@x"})
	saveCloudflareState(dir, cloudflareState{Zone: "tag.ai", Tunnel: "dcp-box", TunnelID: "t1", Status: "healthy", Connector: connector{PID: 1, Heartbeat: heartbeat{Ready: true, Connections: 4}}, Records: []string{"web-box.tag.ai"}})
	if fi, err := os.Stat(cloudflareStatePath(dir)); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("cloudflare.json mode = %v, %v", fi.Mode().Perm(), err)
	}
	cf = readShareStatus(dir).Cloudflare
	if !strings.HasPrefix(cf.Credentials, "Global API Key of me@x (legacy") || !strings.Contains(cf.Credentials, "saved") || cf.Tunnel != "dcp-box: healthy, 4 connections" || len(cf.Records) != 1 {
		t.Errorf("saved state: %+v", cf)
	}

	if err := ForgetCloudflare(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(secretsPath(dir)); !os.IsNotExist(err) {
		t.Error("forget left secrets.json")
	}
	if readShareStatus(dir).Cloudflare.Credentials != "missing" {
		t.Error("forgotten credentials still count")
	}
}

func TestCloudflareBudget_stopsBeforeCloudflareDoes(t *testing.T) {
	saved := cfBudget.limit
	cfBudget.Lock()
	cfBudget.calls, cfBudget.pausedUntil, cfBudget.limit = nil, time.Time{}, 3
	cfBudget.Unlock()
	t.Cleanup(func() { cfBudget.Lock(); cfBudget.calls, cfBudget.limit = nil, saved; cfBudget.Unlock() })
	newFakeCloudflare(t, "tok")
	api := newCFClient(cfAuth{Token: "tok"})
	for i := range 3 {
		if _, err := api.zone(context.Background(), "tag.ai"); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if _, err := api.zone(context.Background(), "tag.ai"); err == nil || !strings.Contains(err.Error(), "its own limit") {
		t.Errorf("the budget let a fourth call through: %v", err)
	}
}

func TestCloudflare429_waitsAsTold(t *testing.T) {
	cfBudget.Lock()
	cfBudget.calls, cfBudget.pausedUntil = nil, time.Time{}
	cfBudget.Unlock()
	t.Cleanup(func() { cfBudget.Lock(); cfBudget.calls, cfBudget.pausedUntil = nil, time.Time{}; cfBudget.Unlock() })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	saved := cloudflareAPI
	cloudflareAPI = srv.URL
	t.Cleanup(func() { cloudflareAPI = saved })
	api := newCFClient(cfAuth{Token: "tok"})
	if _, err := api.zone(context.Background(), "tag.ai"); err == nil || !strings.Contains(err.Error(), "rate-limited") {
		t.Fatalf("429: %v", err)
	}
	if _, paused := cfCalls(); time.Until(paused) < 100*time.Second {
		t.Errorf("paused until %v, want about 2 minutes", paused)
	}
	if _, err := api.zone(context.Background(), "tag.ai"); err == nil || !strings.Contains(err.Error(), "slow down") {
		t.Errorf("a call went out while paused: %v", err)
	}
}

func TestCloudflareCredentialKinds(t *testing.T) {
	for token, want := range map[string]string{"cfat_x": "account API token", "cfut_x": "user API token", "legacy": "API token"} {
		if got := (cfAuth{Token: token}).kind(); got != want {
			t.Errorf("%s: %q, want %q", token, got, want)
		}
	}
	a := authFrom(envMap{"CLOUDFLARE_API_TOKEN": "cfk_abc", "CLOUDFLARE_EMAIL": "me@x"}.get)
	if a.Token != "" || a.Key != "cfk_abc" || !strings.Contains(a.kind(), "Global API Key") {
		t.Errorf("a Global API Key in the token's place: %+v", a)
	}
}

type envMap map[string]string

func (m envMap) get(k string) string { return m[k] }
