package core

// Sharing online through a Cloudflare Tunnel (config "cloudflare", off by
// default). Each app gets https://<app>-<machine>.<zone> ("cloudflareHost"),
// one subdomain level, which Cloudflare's free certificate covers.
//
// The local HTTPS proxy keeps it in place, like the Tailscale entry: a tunnel
// tsp-<machine> managed from Cloudflare's side (no local tunnel config), whose
// one ingress rule sends everything to tsp's host router on 127.0.0.1:<port+1>
// (the router picks the app by hostname); one proxied CNAME per app, commented
// "tsp <machine>" and deleted only when it points at this tunnel; and a
// cloudflared connector it runs and restarts. It signs in with an API token
// (Account › Cloudflare Tunnel › Edit, Zone › DNS › Edit) or a Global API Key
// with its email, from ~/.tsp/secrets.json or the environment.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	cloudflareAPI   = "https://api.cloudflare.com/client/v4" // a test seam
	cloudflareSync  = 5 * time.Minute                        // the tunnel, its ingress and DNS are checked this often, and when the apps change
	tokenPage       = "https://dash.cloudflare.com/profile/api-tokens"
	tokenPermission = "Account › Cloudflare Tunnel › Edit and Zone › DNS › Edit"
)

// The docs page for each kind of problem: every fix comes with one.
const (
	docsSite            = "https://tailscaleproxy.vercel.app"
	docsShare           = docsSite + "/share"
	docsCloudflare      = docsSite + "/share#cloudflare"
	docsCloudflareToken = docsSite + "/share#the-cloudflare-token"
	docsTailscaleSetup  = docsSite + "/installation#3-tailscale-for-online-links"
	docsShareProblems   = docsSite + "/share#when-a-link-does-not-open"
)

var labelRun = regexp.MustCompile(`[^a-z0-9-]+`)

// dnsLabel is s as one DNS label: lowercase letters, digits and dashes, at most 63.
func dnsLabel(s string) string {
	s = strings.Trim(labelRun.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-")
	}
	return s
}

// cloudflareHostname is app's hostname: the host template with {app} (its
// local name, dots as dashes) and {machine} filled in, under the zone.
func cloudflareHostname(cfg Config, app, machine string) (string, error) {
	tmpl := cmpOr(cfg.CloudflareHost, "{app}-{machine}")
	host := strings.NewReplacer("{app}", dnsLabel(strings.ReplaceAll(app, ".", "-")), "{machine}", machine).Replace(tmpl)
	for _, label := range strings.Split(host, ".") {
		if label == "" || dnsLabel(label) != label {
			return "", fmt.Errorf("%q is not a hostname (cloudflareHost %q)", host, tmpl)
		}
	}
	return host + "." + strings.TrimSuffix(cfg.CloudflareZone, "."), nil
}

// --------------------------------------------------------------- credentials

func secretsPath(dir string) string { return filepath.Join(dir, "secrets.json") }

type secrets struct {
	CloudflareToken string `json:"cloudflareToken,omitempty"` // an API token (preferred)
	CloudflareKey   string `json:"cloudflareKey,omitempty"`   // or the Global API Key, with its account's email
	CloudflareEmail string `json:"cloudflareEmail,omitempty"`
}

func loadSecrets(dir string) secrets {
	var s secrets
	if b, err := os.ReadFile(secretsPath(dir)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// saveSecrets writes ~/.tsp/secrets.json, readable by this user only.
func saveSecrets(dir string, s secrets) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	if err := writeFileAtomic(secretsPath(dir), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(secretsPath(dir), 0o600)
}

// cfAuth is how tsp signs in to the Cloudflare API: a token, or a Global API Key with its email.
type cfAuth struct{ Token, Key, Email string }

func (a cfAuth) ok() bool { return a.Token != "" || a.Key != "" && a.Email != "" }

// only is a with one way to sign in: "token" or "key".
func (a cfAuth) only(kind string) cfAuth {
	if kind == "token" {
		return cfAuth{Token: a.Token}
	}
	return cfAuth{Key: a.Key, Email: a.Email}
}

func (a cfAuth) kind() string {
	if a.Token != "" {
		return "API token"
	}
	return "Global API Key of " + a.Email
}

// cloudflareAuth is CLOUDFLARE_API_TOKEN (or CLOUDFLARE_API_KEY with
// CLOUDFLARE_EMAIL) from the environment, else what is saved.
func cloudflareAuth(dir string) cfAuth {
	if env := authFrom(os.Getenv); env.ok() {
		return env
	}
	s := loadSecrets(dir)
	return cfAuth{Token: s.CloudflareToken, Key: s.CloudflareKey, Email: s.CloudflareEmail}
}

// authFrom reads the credentials from get (the environment, or an env file).
func authFrom(get func(string) string) cfAuth {
	return cfAuth{
		Token: strings.TrimSpace(get("CLOUDFLARE_API_TOKEN")),
		Key:   strings.TrimSpace(get("CLOUDFLARE_API_KEY")),
		Email: strings.TrimSpace(get("CLOUDFLARE_EMAIL")),
	}
}

// readEnvFile reads KEY=value lines (export, quotes and comments allowed).
func readEnvFile(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		} else if i := strings.Index(v, " #"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

// --------------------------------------------------------------- the API

type cfClient struct {
	auth cfAuth
	http *http.Client
}

func newCFClient(auth cfAuth) *cfClient {
	return &cfClient{auth: auth, http: &http.Client{Timeout: 20 * time.Second}}
}

// cfError is an API failure.
type cfError struct {
	Status  int
	Message string
}

func (e *cfError) Error() string { return e.Message }

// call sends one API request and decodes its result into out.
func (c *cfClient) call(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, cloudflareAPI+path, rd)
	if err != nil {
		return err
	}
	if c.auth.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.auth.Token)
	} else {
		req.Header.Set("X-Auth-Email", c.auth.Email)
		req.Header.Set("X-Auth-Key", c.auth.Key)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Cloudflare did not answer: %v", err)
	}
	defer resp.Body.Close()
	var env struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	_ = json.Unmarshal(raw, &env)
	if resp.StatusCode >= 300 || !env.Success {
		var msgs []string
		for _, e := range env.Errors {
			msgs = append(msgs, e.Message)
		}
		if len(msgs) == 0 {
			msgs = append(msgs, resp.Status)
		}
		return &cfError{Status: resp.StatusCode, Message: strings.Join(msgs, "; ")}
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

type cfZone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

func (c *cfClient) zone(ctx context.Context, name string) (cfZone, error) {
	var zones []cfZone
	if err := c.call(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(name), nil, &zones); err != nil {
		return cfZone{}, err
	}
	if len(zones) == 0 {
		return cfZone{}, &cfError{Status: 404, Message: "these credentials see no zone " + name}
	}
	return zones[0], nil
}

type cfTunnel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"` // healthy, degraded, inactive, down
	Connections []struct {
		ColoName string `json:"colo_name"`
	} `json:"connections"`
}

// findTunnel is the tunnel named name, if there is one.
func (c *cfClient) findTunnel(ctx context.Context, account, name string) (cfTunnel, bool, error) {
	var found []cfTunnel
	if err := c.call(ctx, http.MethodGet, "/accounts/"+account+"/cfd_tunnel?is_deleted=false&name="+url.QueryEscape(name), nil, &found); err != nil {
		return cfTunnel{}, false, err
	}
	for _, t := range found {
		if t.Name == name {
			return t, true, nil
		}
	}
	return cfTunnel{}, false, nil
}

// tunnel finds the tunnel named name, or creates it (managed from Cloudflare).
func (c *cfClient) tunnel(ctx context.Context, account, name string) (t cfTunnel, created bool, err error) {
	if t, ok, err := c.findTunnel(ctx, account, name); err != nil || ok {
		return t, false, err
	}
	err = c.call(ctx, http.MethodPost, "/accounts/"+account+"/cfd_tunnel", map[string]string{"name": name, "config_src": "cloudflare"}, &t)
	return t, true, err
}

func (c *cfClient) tunnelToken(ctx context.Context, account, id string) (string, error) {
	var token string
	err := c.call(ctx, http.MethodGet, "/accounts/"+account+"/cfd_tunnel/"+id+"/token", nil, &token)
	return token, err
}

// ingress sends everything the tunnel gets to service.
func (c *cfClient) ingress(ctx context.Context, account, id, service string) error {
	body := map[string]any{"config": map[string]any{"ingress": []map[string]any{{"service": service}}}}
	return c.call(ctx, http.MethodPut, "/accounts/"+account+"/cfd_tunnel/"+id+"/configurations", body, nil)
}

type cfRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	TTL     int    `json:"ttl"`
	Comment string `json:"comment,omitempty"`
}

func (c *cfClient) records(ctx context.Context, zone, query string) ([]cfRecord, error) {
	var rs []cfRecord
	err := c.call(ctx, http.MethodGet, "/zones/"+zone+"/dns_records?per_page=5000&"+query, nil, &rs)
	return rs, err
}

func (c *cfClient) addRecord(ctx context.Context, zone string, r cfRecord) error {
	return c.call(ctx, http.MethodPost, "/zones/"+zone+"/dns_records", r, nil)
}

func (c *cfClient) deleteRecord(ctx context.Context, zone, id string) error {
	return c.call(ctx, http.MethodDelete, "/zones/"+zone+"/dns_records/"+id, nil, nil)
}

func (c *cfClient) deleteTunnel(ctx context.Context, account, id string) error {
	_ = c.call(ctx, http.MethodDelete, "/accounts/"+account+"/cfd_tunnel/"+id+"/connections", nil, nil)
	return c.call(ctx, http.MethodDelete, "/accounts/"+account+"/cfd_tunnel/"+id, nil, nil)
}

// checkAccess proves the credentials can do what the share needs: read the
// zone, list tunnels in its account, and list its DNS records.
func (c *cfClient) checkAccess(ctx context.Context, zone string) (cfZone, error) {
	z, err := c.zone(ctx, zone)
	if err != nil {
		return z, err
	}
	var tunnels []cfTunnel
	if err := c.call(ctx, http.MethodGet, "/accounts/"+z.Account.ID+"/cfd_tunnel?per_page=1", nil, &tunnels); err != nil {
		return z, fmt.Errorf("tunnels: %w", err)
	}
	if _, err := c.records(ctx, z.ID, "per_page=1"); err != nil {
		return z, fmt.Errorf("DNS records: %w", err)
	}
	return z, nil
}

// cloudflareProblem turns an API failure into what is wrong, its fix, and the docs.
func cloudflareProblem(err error, zone string) (problem, fix, docs string) {
	var ce *cfError
	if errors.As(err, &ce) {
		switch {
		case ce.Status == 400 || ce.Status == 401 || ce.Status == 403 || strings.Contains(strings.ToLower(ce.Message), "authentication"):
			return "Cloudflare refused the credentials (" + err.Error() + "): they need " + tokenPermission + " for " + zone, tokenPage, docsCloudflareToken
		case ce.Status == 404:
			return err.Error() + ": the credentials need " + tokenPermission + " for it", tokenPage, docsCloudflareToken
		}
		return "Cloudflare: " + err.Error(), "tsp share --json", docsCloudflare
	}
	return err.Error(), "tsp share", docsCloudflare
}

// --------------------------------------------------------------- cloudflared

// cloudflaredPath is cloudflared: on PATH (or where installers put it), else
// the copy tsp keeps in ~/.tsp/tools, downloaded and checksum-verified the
// first time it is needed.
func cloudflaredPath(ctx context.Context, dir string) (string, error) {
	if p := toolPath("cloudflared"); p != "cloudflared" {
		return p, nil
	}
	own := filepath.Join(dir, "tools", "cloudflared"+exeSuffix())
	if _, err := os.Stat(own); err == nil {
		return own, nil
	}
	appLog().Info("cloudflare: downloading cloudflared", "to", own)
	return own, downloadCloudflared(ctx, own)
}

// cloudflaredRelease is cloudflare/cloudflared's latest release (a test seam).
var cloudflaredRelease = "https://api.github.com/repos/cloudflare/cloudflared/releases/latest"

// downloadCloudflared fetches this OS's cloudflared to dest, checked against the
// SHA-256 GitHub publishes for the asset.
func downloadCloudflared(ctx context.Context, dest string) error {
	asset := map[string]string{
		"darwin/arm64": "cloudflared-darwin-arm64.tgz", "darwin/amd64": "cloudflared-darwin-amd64.tgz",
		"linux/amd64": "cloudflared-linux-amd64", "linux/arm64": "cloudflared-linux-arm64",
		"windows/amd64": "cloudflared-windows-amd64.exe",
	}[runtime.GOOS+"/"+runtime.GOARCH]
	if asset == "" {
		return fmt.Errorf("no cloudflared download for %s/%s: install it (https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/)", runtime.GOOS, runtime.GOARCH)
	}
	body, err := fetch(ctx, cloudflaredRelease)
	if err != nil {
		return err
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"` // sha256:<hex>
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return fmt.Errorf("reading cloudflared's latest release: %v", err)
	}
	for _, a := range rel.Assets {
		if a.Name != asset {
			continue
		}
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok {
			return fmt.Errorf("cloudflared %s has no published checksum: install it yourself (brew install cloudflared)", asset)
		}
		data, err := fetch(ctx, a.URL)
		if err != nil {
			return err
		}
		if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != strings.ToLower(sum) {
			return fmt.Errorf("%s does not match its checksum: not installed", asset)
		}
		if strings.HasSuffix(asset, ".tgz") {
			var out bytes.Buffer
			if err := extractTarGzEntry(bytes.NewReader(data), "cloudflared", &out); err != nil {
				return err
			}
			data = out.Bytes()
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(dest, data, 0o755); err != nil {
			return err
		}
		appLog().Info("cloudflare: cloudflared installed", "release", rel.TagName, "sha256", sum[:12])
		return nil
	}
	return fmt.Errorf("cloudflared's latest release has no %s", asset)
}

// --------------------------------------------------------------- the share

// cloudflareShare is the Cloudflare half of a sharer.
type cloudflareShare struct {
	mu        sync.Mutex
	synced    time.Time
	key       string // zone, host template, machine, port, credentials: a change syncs at once
	hosts     []string
	account   string
	zoneID    string
	tunnel    cfTunnel
	token     string // the connector's
	connector *exec.Cmd
	exited    chan struct{}
	started   time.Time
	statusAt  time.Time
	tried     time.Time // the last sync, done or not: a problem is retried every 30 seconds
	fix, docs string    // the last problem's
	router    *http.Server
	routerAt  string
	routes    sync.Map // hostname → Service, for the router
	problem   string
}

// look brings the Cloudflare share in line with cfg and the apps in snap.
func (c *cloudflareShare) look(ctx context.Context, dir string, cfg Config, snap map[string]Service, metrics *proxyMetrics) *providerState {
	c.mu.Lock()
	defer c.mu.Unlock()
	ps := &providerState{Apps: []onlineApp{}}
	fail := func(problem, fix, docs string) *providerState {
		ps.Problem, ps.Fix, ps.Docs = problem, fix, docs
		if problem != c.problem {
			appLog().Warn("cloudflare: not online", "problem", problem, "fix", fix)
		}
		c.problem, c.fix, c.docs = problem, fix, docs
		return ps
	}
	if cfg.CloudflareZone == "" {
		return fail("no Cloudflare zone", "tsp share cloudflare on --zone example.com", docsCloudflare)
	}
	auth := cloudflareAuth(dir)
	if !auth.ok() {
		return fail("no Cloudflare credentials", "tsp share cloudflare on --zone "+cfg.CloudflareZone+" --env-file <file with CLOUDFLARE_API_TOKEN>", docsCloudflareToken)
	}
	machine := machineLabel()
	if machine == "" {
		return fail("this machine has no name for its hostnames", "tsp doctor", docsCloudflare)
	}

	// The apps and their hostnames.
	hosts := map[string]Service{}
	for _, svc := range snap {
		if svc.Share == "private" {
			continue // a project that says "private" stays on the tailnet
		}
		host, err := cloudflareHostname(cfg, svc.Name, machine)
		if err != nil {
			return fail(err.Error(), "tsp share cloudflare on --host '{app}-{machine}'", docsCloudflare)
		}
		hosts[host] = svc
	}
	names := make([]string, 0, len(hosts))
	for h := range hosts {
		names = append(names, h)
	}
	slices.Sort(names)
	c.routes.Range(func(k, _ any) bool {
		if _, ok := hosts[k.(string)]; !ok {
			c.routes.Delete(k)
		}
		return true
	})
	for h, svc := range hosts {
		c.routes.Store(h, svc)
	}

	// The router cloudflared sends everything to.
	routerAt := net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port+1))
	if c.router != nil && c.routerAt != routerAt {
		_ = c.router.Close()
		c.router = nil
	}
	if c.router == nil {
		ln, err := net.Listen("tcp", routerAt)
		if err != nil {
			return fail(fmt.Sprintf("cannot listen on %s for the tunnel: %v", routerAt, err), "something else holds the port: tsp configure --port <free port> (the tunnel uses the next one)", docsShareProblems)
		}
		c.router = newServer(routerAt, c.hostHandler(cfg.ForwardHost, metrics))
		c.routerAt = routerAt
		go func(srv *http.Server, ln net.Listener) { _ = srv.Serve(ln) }(c.router, ln)
	}

	// The tunnel, its ingress and DNS: at once when something changed, else every cloudflareSync.
	key := strings.Join([]string{cfg.CloudflareZone, cfg.CloudflareHost, machine, routerAt, auth.Token, auth.Key}, "|")
	changed := key != c.key || !slices.Equal(names, c.hosts)
	if changed && time.Since(c.tried) > 2*time.Second || time.Since(c.synced) > cloudflareSync || c.problem != "" && time.Since(c.tried) > 30*time.Second {
		c.tried = time.Now()
		if err := c.sync(ctx, cfg, machine, routerAt, auth, names); err != nil {
			problem, fix, docs := cloudflareProblem(err, cfg.CloudflareZone)
			c.record(dir, cfg.CloudflareZone, auth, problem)
			return fail(problem, fix, docs)
		}
		c.key, c.hosts, c.synced = key, names, time.Now()
		c.record(dir, cfg.CloudflareZone, auth, "")
	} else if c.problem != "" {
		return fail(c.problem, c.fix, c.docs) // until the next try
	}

	// The connector.
	bin, err := cloudflaredPath(ctx, dir)
	if err != nil {
		return fail("cloudflared is missing and could not be downloaded: "+err.Error(), "brew install cloudflared", docsCloudflare)
	}
	if err := c.runConnector(dir, bin); err != nil {
		return fail(err.Error(), "tsp logs", docsShareProblems)
	}
	if time.Since(c.statusAt) > 30*time.Second { // the tunnel's health as Cloudflare sees it
		var t cfTunnel
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := newCFClient(auth).call(sctx, http.MethodGet, "/accounts/"+c.account+"/cfd_tunnel/"+c.tunnel.ID, nil, &t); err == nil {
			if t.Status != c.tunnel.Status {
				appLog().Info("cloudflare: tunnel "+t.Status, "tunnel", t.Name, "connections", len(t.Connections))
			}
			c.tunnel = t
		}
		cancel()
		c.statusAt = time.Now()
		c.record(dir, cfg.CloudflareZone, auth, "")
	}

	if c.problem != "" {
		appLog().Info("cloudflare: online", "tunnel", c.tunnel.Name, "apps", len(names))
	}
	c.problem = ""
	ps.Base = "https://" + strings.NewReplacer("{app}", "*", "{machine}", machine).Replace(cmpOr(cfg.CloudflareHost, "{app}-{machine}")) + "." + cfg.CloudflareZone
	ps.Detail = fmt.Sprintf("tunnel %s: %s, %d connections", c.tunnel.Name, cmpOr(c.tunnel.Status, "connecting"), len(c.tunnel.Connections))
	for _, h := range names {
		svc := hosts[h]
		ps.Apps = append(ps.Apps, onlineApp{
			Slug: strings.TrimSuffix(h, "."+cfg.CloudflareZone), Name: svc.Name, Port: svc.Port, PID: svc.PID,
			Runtime: svc.Runtime, Dir: svc.Dir, URL: "https://" + h, Public: true,
		})
	}
	return ps
}

// sync makes the tunnel, its ingress and one CNAME per hostname what they should be.
func (c *cloudflareShare) sync(ctx context.Context, cfg Config, machine, routerAt string, auth cfAuth, hosts []string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	api := newCFClient(auth)
	zone, err := api.zone(ctx, cfg.CloudflareZone)
	if err != nil {
		return err
	}
	tunnel, created, err := api.tunnel(ctx, zone.Account.ID, "tsp-"+machine)
	if err != nil {
		return err
	}
	if created {
		appLog().Info("cloudflare: tunnel created", "tunnel", tunnel.Name, "id", tunnel.ID)
	}
	if err := api.ingress(ctx, zone.Account.ID, tunnel.ID, "http://"+routerAt); err != nil {
		return err
	}
	tok, err := api.tunnelToken(ctx, zone.Account.ID, tunnel.ID)
	if err != nil {
		return err
	}
	target := tunnel.ID + ".cfargotunnel.com"
	ours, err := api.records(ctx, zone.ID, "type=CNAME&content="+url.QueryEscape(target))
	if err != nil {
		return err
	}
	have := map[string]string{} // name → record id
	for _, r := range ours {
		have[r.Name] = r.ID
	}
	var conflicts []string
	for _, h := range hosts {
		if _, ok := have[h]; ok {
			continue
		}
		taken, err := api.records(ctx, zone.ID, "name="+url.QueryEscape(h))
		if err != nil {
			return err
		}
		if len(taken) > 0 {
			conflicts = append(conflicts, h)
			continue
		}
		if err := api.addRecord(ctx, zone.ID, cfRecord{Type: "CNAME", Name: h, Content: target, Proxied: true, TTL: 1, Comment: "tsp " + machine}); err != nil {
			return err
		}
		appLog().Info("cloudflare: DNS record added", "host", h)
	}
	for name, id := range have {
		if !slices.Contains(hosts, name) {
			if err := api.deleteRecord(ctx, zone.ID, id); err != nil {
				return err
			}
			appLog().Info("cloudflare: DNS record removed", "host", name)
		}
	}
	if tok != c.token && c.connector != nil {
		c.stopConnector() // a new tunnel or token: the connector starts again with it
	}
	if tunnel.Status == "" {
		tunnel.Status = c.tunnel.Status
	}
	c.account, c.zoneID, c.tunnel, c.token = zone.Account.ID, zone.ID, tunnel, tok
	c.hosts = slices.DeleteFunc(slices.Clone(hosts), func(h string) bool { return slices.Contains(conflicts, h) })
	if len(conflicts) > 0 {
		return &cfError{Message: "these hostnames already have DNS records tsp did not make: " + strings.Join(conflicts, ", ") + " (change cloudflareHost, or remove them)"}
	}
	return nil
}

// runConnector keeps cloudflared running for the tunnel, restarting it after it
// exits. The token goes in its environment, never on its command line (other
// users can read those).
func (c *cloudflareShare) runConnector(dir, bin string) error {
	if c.connector != nil {
		select {
		case <-c.exited:
			c.connector = nil
			appLog().Warn("cloudflare: connector exited", "after", time.Since(c.started).Round(time.Second).String())
			if time.Since(c.started) < 5*time.Second {
				return errors.New("cloudflared exits right after it starts: see ~/.tsp/logs/cloudflared.log")
			}
		default:
			return nil
		}
	}
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(logs, "cloudflared.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if fi, err := logf.Stat(); err == nil && fi.Size() > 8<<20 {
		_ = logf.Truncate(0)
	}
	cmd := exec.Command(bin, "tunnel", "--no-autoupdate", "run")
	cmd.Env = append(os.Environ(), "TUNNEL_TOKEN="+c.token)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		_ = logf.Close()
		return fmt.Errorf("cannot start cloudflared: %v", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); _ = logf.Close(); close(exited) }()
	c.connector, c.exited, c.started = cmd, exited, time.Now()
	appLog().Info("cloudflare: connector started", "tunnel", c.tunnel.Name, "pid", cmd.Process.Pid, "log", filepath.Join(logs, "cloudflared.log"))
	return nil
}

func (c *cloudflareShare) stopConnector() {
	if c.connector == nil {
		return
	}
	_ = c.connector.Process.Signal(os.Interrupt)
	select {
	case <-c.exited:
	case <-time.After(5 * time.Second):
		_ = c.connector.Process.Kill()
		<-c.exited
	}
	c.connector = nil
	appLog().Info("cloudflare: connector stopped", "tunnel", c.tunnel.Name)
}

// stop ends the connector and the router (the tunnel and DNS stay, for the
// next worker or when sharing comes back).
func (c *cloudflareShare) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopConnector()
	if c.router != nil {
		_ = c.router.Close()
		c.router = nil
	}
	c.key, c.hosts, c.problem = "", nil, ""
}

// hostHandler is the tunnel's router: the hostname picks the app; the request
// reaches it as a local one, path unchanged. It comes from the internet, so it
// carries no identity an app could trust: Tailscale's identity headers (an app
// behind Tailscale Serve may read them) are dropped, and X-Forwarded-For is the
// visitor Cloudflare names, not this machine.
func (c *cloudflareShare) hostHandler(forwardHost bool, m *proxyMetrics) http.Handler {
	proxy := newAppProxy(forwardHost)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mw := newMeteredWriter(w)
		for k := range r.Header {
			if strings.HasPrefix(k, "Tailscale-") {
				r.Header.Del(k)
			}
		}
		r.Header.Del("X-Forwarded-For")
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("Cf-Connecting-Ip"))); ip != nil {
			r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
		} else {
			r.RemoteAddr = "0.0.0.0:0" // never 127.0.0.1: the visitor is not local
		}
		v, ok := c.routes.Load(hostOnly(r.Host))
		var svc Service
		if ok {
			svc = v.(Service)
			tgt := target{host: svc.upstreamHost(), port: svc.Port, path: r.URL.Path}
			proxy.ServeHTTP(mw, r.WithContext(context.WithValue(r.Context(), targetKey{}, tgt)))
		} else {
			http.Error(mw, "tsp: no app at this address", http.StatusNotFound) // never lists what runs
		}
		status, ttfb := mw.result()
		m.record(svc.Slug, status, ttfb, mw.bytes, mw.failed)
	})
}

// purgeCloudflare deletes the tunnel tsp-<machine> and every DNS record that
// points at it (tsp share cloudflare off --purge).
func purgeCloudflare(ctx context.Context, cfg Config, auth cfAuth) (int, error) {
	api := newCFClient(auth)
	zone, err := api.zone(ctx, cfg.CloudflareZone)
	if err != nil {
		return 0, err
	}
	t, ok, err := api.findTunnel(ctx, zone.Account.ID, "tsp-"+machineLabel())
	if err != nil || !ok {
		return 0, err
	}
	recs, err := api.records(ctx, zone.ID, "type=CNAME&content="+url.QueryEscape(t.ID+".cfargotunnel.com"))
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, r := range recs {
		if err := api.deleteRecord(ctx, zone.ID, r.ID); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, api.deleteTunnel(ctx, zone.Account.ID, t.ID)
}

func cmpOr(s, or string) string {
	if s == "" {
		return or
	}
	return s
}

// cloudflareState is what tsp made in Cloudflare and how it was last seen:
// ~/.tsp/cloudflare.json, written after each sync and health check, for tsp
// share, the dashboard and the desktop app.
type cloudflareState struct {
	Zone        string    `json:"zone"`
	ZoneID      string    `json:"zoneId"`
	Account     string    `json:"account"`
	AccountName string    `json:"accountName,omitempty"`
	Tunnel      string    `json:"tunnel"`
	TunnelID    string    `json:"tunnelId"`
	Status      string    `json:"status,omitempty"` // healthy, degraded, inactive, down
	Connections int       `json:"connections"`
	Records     []string  `json:"records"`     // the hostnames of tsp's DNS records
	Credentials string    `json:"credentials"` // which ones work: API token, or Global API Key of <email>
	SyncedAt    time.Time `json:"syncedAt,omitzero"`
	CheckedAt   time.Time `json:"checkedAt,omitzero"` // the tunnel's health
	LastError   string    `json:"lastError,omitempty"`
}

func cloudflareStatePath(dir string) string { return filepath.Join(dir, "cloudflare.json") }

func loadCloudflareState(dir string) (cloudflareState, bool) {
	var st cloudflareState
	b, err := os.ReadFile(cloudflareStatePath(dir))
	return st, err == nil && json.Unmarshal(b, &st) == nil
}

func saveCloudflareState(dir string, st cloudflareState) {
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := writeFileAtomic(cloudflareStatePath(dir), append(b, '\n'), 0o600); err != nil { // the account and its email: this user's only
		appLog().Warn("writing cloudflare.json", "err", err)
	}
	_ = os.Chmod(cloudflareStatePath(dir), 0o600)
}

// record keeps the share's view in cloudflare.json.
func (c *cloudflareShare) record(dir, zone string, auth cfAuth, lastErr string) {
	st, _ := loadCloudflareState(dir)
	st.Zone, st.Credentials, st.LastError = zone, auth.kind(), lastErr
	if c.tunnel.ID != "" {
		st.ZoneID, st.Account, st.Tunnel, st.TunnelID = c.zoneID, c.account, c.tunnel.Name, c.tunnel.ID
		st.Status, st.Connections = c.tunnel.Status, len(c.tunnel.Connections)
		st.Records, st.SyncedAt, st.CheckedAt = slices.Clone(c.hosts), c.synced, c.statusAt
	}
	if st.Records == nil {
		st.Records = []string{}
	}
	saveCloudflareState(dir, st)
}

// resync makes the next look sync with Cloudflare at once (tsp reload).
func (c *cloudflareShare) resync() {
	c.mu.Lock()
	c.key, c.statusAt, c.tried = "", time.Time{}, time.Time{}
	c.mu.Unlock()
}
