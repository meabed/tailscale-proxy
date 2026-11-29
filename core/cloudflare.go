package core

// Sharing online through a Cloudflare Tunnel (config "cloudflare", off by
// default). Each app gets https://<app>-<machine>.<zone> ("cloudflareHost"),
// one subdomain level, which Cloudflare's free certificate covers.
//
// The local HTTPS proxy keeps it in place, like the Tailscale entry: a tunnel
// dcp-<machine> managed from Cloudflare's side (no local tunnel config), whose
// one ingress rule sends everything to dcp's host router on 127.0.0.1:<port+1>
// (the router picks the app by hostname); one proxied CNAME per app, commented
// "dcp <machine>" and deleted only when it points at this tunnel; and a
// cloudflared connector it runs and restarts. It signs in with an API token
// (Account › Cloudflare Tunnel › Edit, Zone › DNS › Edit) or a Global API Key
// with its email, from ~/.dcp/secrets.json or the environment.

import (
	"bufio"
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
	cloudflareAPI  = "https://api.cloudflare.com/client/v4" // a test seam
	cloudflareSync = 5 * time.Minute                        // the tunnel, its ingress and DNS are checked this often, and when the apps change
	// connectorGrace is how long cloudflared may stay without a connection before
	// dcp restarts it: cloudflared reconnects by itself first. After sleep or a
	// network change it gets connectorShaken; each restart in a row doubles it, to
	// connectorGraceMax.
	connectorGrace    = 90 * time.Second
	connectorShaken   = 20 * time.Second
	connectorGraceMax = 10 * time.Minute
	wakeGap           = time.Minute // a look this late means the machine slept
	networkKey        = addressKey  // a test seam: this machine's addresses, to see the network change
	tokenPage         = "https://dash.cloudflare.com/profile/api-tokens"
	tokenPermission   = "Account › Cloudflare Tunnel › Edit and Zone › DNS › Edit"
)

// The docs page for each kind of problem: every fix comes with one.
const (
	docsSite            = "https://dev-code-proxy.com"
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

// saveSecrets writes ~/.dcp/secrets.json, readable by this user only.
func saveSecrets(dir string, s secrets) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	if err := writeFileAtomic(secretsPath(dir), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(secretsPath(dir), 0o600)
}

// cfAuth is how dcp signs in to the Cloudflare API: a token, or a Global API Key with its email.
type cfAuth struct{ Token, Key, Email string }

func (a cfAuth) ok() bool { return a.Token != "" || a.Key != "" && a.Email != "" }

// only is a with one way to sign in: "token" or "key".
func (a cfAuth) only(kind string) cfAuth {
	if kind == "token" {
		return cfAuth{Token: a.Token}
	}
	return cfAuth{Key: a.Key, Email: a.Email}
}

// kind names the credentials, from Cloudflare's scannable prefixes: cfat_ an
// account API token, cfut_ a user API token, cfk_ the Global API Key (legacy:
// full access to everything the user can reach).
func (a cfAuth) kind() string {
	switch {
	case strings.HasPrefix(a.Token, "cfat_"):
		return "account API token"
	case strings.HasPrefix(a.Token, "cfut_"):
		return "user API token"
	case a.Token != "":
		return "API token"
	}
	return "Global API Key of " + a.Email + " (legacy, full access)"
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
	a := cfAuth{
		Token: strings.TrimSpace(get("CLOUDFLARE_API_TOKEN")),
		Key:   strings.TrimSpace(get("CLOUDFLARE_API_KEY")),
		Email: strings.TrimSpace(get("CLOUDFLARE_EMAIL")),
	}
	if strings.HasPrefix(a.Token, "cfk_") && a.Key == "" { // a Global API Key in the token's place
		a.Key, a.Token = a.Token, ""
	}
	return a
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

// The Cloudflare API allows 1,200 requests per 5 minutes per user, counted
// across the dashboard and every token, and blocks the user for 5 minutes past
// it. dcp keeps to a fraction of that, and stops at once when Cloudflare says
// to slow down, until the time it names.
var cfBudget = struct {
	sync.Mutex
	calls       []time.Time
	pausedUntil time.Time
	limit       int // calls per 5 minutes dcp allows itself
}{limit: 300}

// cfCalls is how many API calls dcp made in the last 5 minutes, and until when
// Cloudflare asked it to pause.
func cfCalls() (int, time.Time) {
	cfBudget.Lock()
	defer cfBudget.Unlock()
	cutoff := time.Now().Add(-5 * time.Minute)
	cfBudget.calls = slices.DeleteFunc(cfBudget.calls, func(t time.Time) bool { return t.Before(cutoff) })
	return len(cfBudget.calls), cfBudget.pausedUntil
}

// spend takes one call from the budget, or says why not.
func spend() error {
	n, paused := cfCalls()
	cfBudget.Lock()
	defer cfBudget.Unlock()
	switch {
	case time.Now().Before(paused):
		return &cfError{Status: 429, Message: "Cloudflare asked dcp to slow down: it waits until " + paused.Format("15:04:05")}
	case n >= cfBudget.limit:
		return &cfError{Status: 429, Message: fmt.Sprintf("dcp made %d Cloudflare API calls in 5 minutes, its own limit (Cloudflare allows 1200): it waits", n)}
	}
	cfBudget.calls = append(cfBudget.calls, time.Now())
	return nil
}

// call sends one API request and decodes its result into out.
func (c *cfClient) call(ctx context.Context, method, path string, body, out any) error {
	if err := spend(); err != nil {
		return err
	}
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
	req.Header.Set("User-Agent", "dev-code-proxy/"+Version)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Cloudflare did not answer: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := 5 * time.Minute // what Cloudflare blocks for, unless it says otherwise
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = time.Duration(s) * time.Second
		}
		cfBudget.Lock()
		cfBudget.pausedUntil = time.Now().Add(wait)
		cfBudget.Unlock()
		appLog().Warn("cloudflare: rate limited", "wait", wait.String())
		return &cfError{Status: 429, Message: "Cloudflare rate-limited the API (1200 calls per 5 minutes per user, the dashboard's too): dcp waits " + wait.String()}
	}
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
	// CreatedOn is when Cloudflare made the record (read only).
	CreatedOn time.Time `json:"created_on,omitzero"`
}

// dcpComment is the note on each DNS record dcp makes, shown in Cloudflare's
// dashboard and searchable there: which machine, which app, since when, and
// what made it. dcp finds its own records by it (and by the tunnel they point
// at) to move or clean them up. Cloudflare allows 100 characters on every plan.
func dcpComment(machine, app string, made time.Time) string {
	c := fmt.Sprintf("dcp %s · %s · %s · dev-code-proxy.com", machine, app, made.UTC().Format("2006-01-02"))
	if len(c) > 100 {
		c = strings.ToValidUTF8(c[:100], "")
	}
	return c
}

// isDcpRecord says whether r is one dcp made on this machine: it points at the
// machine's tunnel, or carries its comment (also the older "dcp <machine>").
func isDcpRecord(r cfRecord, machine, tunnelID string) bool {
	return tunnelID != "" && r.Content == tunnelID+".cfargotunnel.com" || r.Comment == "dcp "+machine || strings.HasPrefix(r.Comment, "dcp "+machine+" · ")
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

// tokenInfo is a token's state as Cloudflare reports it.
type tokenInfo struct {
	Status    string    `json:"status"` // active, disabled, expired
	ExpiresOn time.Time `json:"expires_on,omitzero"`
}

// verifyToken asks Cloudflare about the token: a user token at
// /user/tokens/verify, an account token at /accounts/<id>/tokens/verify.
// The Global API Key has nothing to verify (it never expires).
func (c *cfClient) verifyToken(ctx context.Context, account string) (tokenInfo, error) {
	var ti tokenInfo
	if c.auth.Token == "" {
		return tokenInfo{Status: "active"}, nil
	}
	path := "/user/tokens/verify"
	if strings.HasPrefix(c.auth.Token, "cfat_") && account != "" {
		path = "/accounts/" + account + "/tokens/verify"
	}
	err := c.call(ctx, http.MethodGet, path, nil, &ti)
	if err != nil && path == "/user/tokens/verify" && account != "" { // an account token from before the prefixes
		err = c.call(ctx, http.MethodGet, "/accounts/"+account+"/tokens/verify", nil, &ti)
	}
	if err == nil && ti.Status != "active" {
		err = &cfError{Status: 403, Message: "the token is " + ti.Status}
	}
	return ti, err
}

// describe is ti for people: active, expires 2027-01-31 (in 64 days).
func (ti tokenInfo) describe() string {
	if ti.ExpiresOn.IsZero() {
		return ti.Status + ", no expiry"
	}
	days := int(time.Until(ti.ExpiresOn).Hours() / 24)
	return fmt.Sprintf("%s, expires %s (in %d days)", ti.Status, ti.ExpiresOn.Format("2006-01-02"), days)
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
		return "Cloudflare: " + err.Error(), "dcp cloudflare --json", docsCloudflare
	}
	return err.Error(), "dcp cloudflare", docsCloudflare
}

// --------------------------------------------------------------- cloudflared

// cloudflaredPath is cloudflared: on PATH (or where installers put it), else
// the copy dcp keeps in ~/.dcp/tools, downloaded and checksum-verified the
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

// cloudflareShare is the Cloudflare half of a sharer. It spends few API calls:
// the zone, account and tunnel IDs are looked up once and kept (in memory and
// cloudflare.json, so a new worker reuses them), the ingress and the connector
// token are set or read only when they change, and the connector's health comes
// from cloudflared's own /ready, on this machine. A steady state costs two calls
// every five minutes: the tunnel's status and the DNS records.
type cloudflareShare struct {
	mu        sync.Mutex
	loaded    bool
	synced    time.Time
	tried     time.Time // the last sync, done or not: a problem is retried every 30 seconds
	key       string    // zone, host template, machine, port, credentials: a change syncs at once
	hosts     []string
	zoneName  string
	zoneID    string
	account   string
	accName   string
	tunnel    cfTunnel
	ingressAt string // the router address the ingress sends to
	token     string // the connector's
	tokenInfo tokenInfo
	tokenAt   time.Time
	connector *exec.Cmd
	exited    chan struct{}
	started   time.Time
	metrics   string // cloudflared's metrics address, from its log
	version   string // cloudflared's
	beat      heartbeat
	unready   time.Time // since when the running connector has had no connection
	restarts  int       // watchdog restarts in a row (reset once it connects)
	crashes   int       // exits right after starting, in a row
	nextStart time.Time // no start before this after a crash (backoff)
	lastStart string    // why the connector last (re)started, for status
	lookedAt  time.Time // the last look: a long gap is sleep
	netKey    string
	shaken    time.Time // the last sleep or network change
	shakenBy  string    // which of the two
	statusAt  time.Time // the tunnel's status last asked of Cloudflare outside a sync
	router    *http.Server
	routerAt  string
	routes    sync.Map // hostname → Service, for the router
	problem   string
	fix, docs string // the last problem's
	written   time.Time
}

// heartbeat is the connector as cloudflared itself reports it on /ready.
type heartbeat struct {
	Ready       bool      `json:"ready"`
	Connections int       `json:"connections"`
	ConnectorID string    `json:"connectorId,omitempty"`
	CheckedAt   time.Time `json:"checkedAt,omitzero"`
	Error       string    `json:"error,omitempty"`
}

// look brings the Cloudflare share in line with cfg and the apps in snap.
func (c *cloudflareShare) look(ctx context.Context, dir string, cfg Config, snap map[string]Service, metrics *proxyMetrics) *providerState {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded { // what an earlier worker learnt: no lookups again
		c.loaded = true
		if st, ok := loadCloudflareState(dir); ok && st.Zone == cfg.CloudflareZone {
			c.zoneName, c.zoneID, c.account, c.accName = st.Zone, st.ZoneID, st.Account, st.AccountName
			c.tunnel = cfTunnel{ID: st.TunnelID, Name: st.Tunnel, Status: st.Status}
			c.ingressAt = st.Ingress
		}
	}
	ps := &providerState{Apps: []onlineApp{}}
	auth := cloudflareAuth(dir)
	fail := func(problem, fix, docs string) *providerState {
		ps.Problem, ps.Fix, ps.Docs = problem, fix, docs
		if problem != c.problem {
			appLog().Warn("cloudflare: not online", "problem", problem, "fix", fix)
		}
		c.problem, c.fix, c.docs = problem, fix, docs
		c.record(dir, cfg.CloudflareZone, auth, true)
		return ps
	}
	if cfg.CloudflareZone == "" {
		return fail("no Cloudflare zone", "dcp cloudflare on --zone example.com", docsCloudflare)
	}
	if !auth.ok() {
		return fail("no Cloudflare credentials", "dcp cloudflare on --env-file <file with CLOUDFLARE_API_TOKEN>", docsCloudflareToken)
	}
	machine := machineLabel()
	if machine == "" {
		return fail("this machine has no name for its hostnames", "dcp doctor", docsCloudflare)
	}

	// The apps and their hostnames.
	hosts := map[string]Service{}
	for _, svc := range snap {
		if svc.Share == "private" {
			continue // a project that says "private" stays on the tailnet
		}
		host, err := cloudflareHostname(cfg, svc.Name, machine)
		if err != nil {
			return fail(err.Error(), "dcp cloudflare on --host '{app}-{machine}'", docsCloudflare)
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
			return fail(fmt.Sprintf("cannot listen on %s for the tunnel: %v", routerAt, err), "something else holds the port: dcp configure --port <free port> (the tunnel uses the next one)", docsShareProblems)
		}
		c.router = newServer(routerAt, c.hostHandler(cfg.ForwardHost, metrics))
		c.routerAt = routerAt
		go func(srv *http.Server, ln net.Listener) { _ = srv.Serve(ln) }(c.router, ln)
	}

	// The tunnel, its ingress and DNS: at once when something changed (2s apart
	// at most), else every cloudflareSync; a problem is retried every 30 seconds.
	key := strings.Join([]string{cfg.CloudflareZone, cfg.CloudflareHost, machine, routerAt, auth.Token, auth.Key}, "|")
	changed := key != c.key || !slices.Equal(names, c.hosts)
	if changed && time.Since(c.tried) > 2*time.Second || time.Since(c.synced) > cloudflareSync || c.problem != "" && time.Since(c.tried) > 30*time.Second {
		c.tried = time.Now()
		apps := make(map[string]string, len(hosts))
		for h, svc := range hosts {
			apps[h] = svc.Name
		}
		if err := c.sync(ctx, cfg, machine, routerAt, auth, names, apps); err != nil {
			problem, fix, docs := cloudflareProblem(err, cfg.CloudflareZone)
			return fail(problem, fix, docs)
		}
		c.key, c.hosts, c.synced = key, names, time.Now()
	} else if c.problem != "" {
		return fail(c.problem, c.fix, c.docs) // until the next try
	}

	// The connector, and its heartbeat.
	c.watchNetwork()
	bin, err := cloudflaredPath(ctx, dir)
	if err != nil {
		return fail("cloudflared is missing and could not be downloaded: "+err.Error(), "brew install cloudflared", docsCloudflare)
	}
	if err := c.runConnector(dir, bin); err != nil {
		return fail(err.Error(), "dcp logs", docsShareProblems)
	}
	c.checkHeartbeat()
	c.watchConnector()
	if c.beat.Ready && c.tunnel.Status != "healthy" && time.Since(c.synced) > 15*time.Second && time.Since(c.statusAt) > time.Minute {
		// The connector says it is connected while Cloudflare last said otherwise
		// (the status from before it connected): ask once, not at every look.
		c.statusAt = time.Now()
		var t cfTunnel
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := newCFClient(auth).call(sctx, http.MethodGet, "/accounts/"+c.account+"/cfd_tunnel/"+c.tunnel.ID, nil, &t); err == nil && t.ID != "" {
			if t.Status != c.tunnel.Status {
				appLog().Info("cloudflare: tunnel "+t.Status, "tunnel", t.Name, "colos", strings.Join(t.colos(), ","))
			}
			c.tunnel = t
			c.written = time.Time{} // record it now
		}
		cancel()
	}

	if c.problem != "" {
		appLog().Info("cloudflare: online", "tunnel", c.tunnel.Name, "apps", len(names))
	}
	c.problem = ""
	ps.Base = "https://" + strings.NewReplacer("{app}", "<app>", "{machine}", machine).Replace(cmpOr(cfg.CloudflareHost, "{app}-{machine}")) + "." + cfg.CloudflareZone
	ps.Detail = c.detail()
	for _, h := range names {
		svc := hosts[h]
		ps.Apps = append(ps.Apps, onlineApp{
			Slug: strings.TrimSuffix(h, "."+cfg.CloudflareZone), Name: svc.Name, Port: svc.Port, PID: svc.PID,
			Runtime: svc.Runtime, Dir: svc.Dir, URL: "https://" + h, Public: true,
		})
	}
	c.record(dir, cfg.CloudflareZone, auth, false)
	return ps
}

// detail is the tunnel in one line: dcp-bigfoot: healthy, 4 connections (iad08, ewr02).
func (c *cloudflareShare) detail() string {
	d := fmt.Sprintf("tunnel %s: %s", c.tunnel.Name, cmpOr(c.tunnel.Status, "connecting"))
	switch {
	case c.beat.Ready:
		d += fmt.Sprintf(", %d connections", c.beat.Connections)
	case !c.beat.CheckedAt.IsZero():
		d += ", connector not ready"
	}
	if colos := c.tunnel.colos(); len(colos) > 0 {
		d += " (" + strings.Join(colos, ", ") + ")"
	}
	return d
}

// colos are the Cloudflare data centres the tunnel's connections end at.
func (t cfTunnel) colos() []string {
	var out []string
	for _, c := range t.Connections {
		if c.ColoName != "" && !slices.Contains(out, c.ColoName) {
			out = append(out, c.ColoName)
		}
	}
	return out
}

// checkHeartbeat asks cloudflared's /ready (on this machine, no API call)
// whether it holds connections to Cloudflare.
func (c *cloudflareShare) checkHeartbeat() {
	if c.metrics == "" {
		return
	}
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get("http://" + c.metrics + "/ready")
	hb := heartbeat{CheckedAt: time.Now()}
	if err != nil {
		hb.Error = err.Error()
	} else {
		var r struct {
			Status           int    `json:"status"`
			ReadyConnections int    `json:"readyConnections"`
			ConnectorID      string `json:"connectorId"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&r)
		_ = resp.Body.Close()
		hb.Ready, hb.Connections, hb.ConnectorID = resp.StatusCode == http.StatusOK, r.ReadyConnections, r.ConnectorID
	}
	if hb.Ready != c.beat.Ready || hb.Connections != c.beat.Connections {
		appLog().Info("cloudflare: connector", "ready", hb.Ready, "connections", hb.Connections)
	}
	c.beat = hb
}

// sync makes the tunnel, its ingress and one CNAME per hostname what they
// should be, asking Cloudflare only for what it does not know or what changed.
func (c *cloudflareShare) sync(ctx context.Context, cfg Config, machine, routerAt string, auth cfAuth, hosts []string, apps map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	api := newCFClient(auth)
	if c.zoneID == "" || c.zoneName != cfg.CloudflareZone {
		zone, err := api.zone(ctx, cfg.CloudflareZone)
		if err != nil {
			return err
		}
		c.zoneName, c.zoneID, c.account, c.accName = zone.Name, zone.ID, zone.Account.ID, zone.Account.Name
		c.tunnel, c.ingressAt, c.token = cfTunnel{}, "", ""
	}
	if auth.Token != "" && time.Since(c.tokenAt) > time.Hour { // a token's status and expiry, hourly (the Global API Key has neither)
		ti, err := api.verifyToken(ctx, c.account)
		if err != nil {
			return err
		}
		c.tokenInfo, c.tokenAt = ti, time.Now()
	} else if auth.Token == "" {
		c.tokenInfo = tokenInfo{}
	}
	name := "dcp-" + machine
	if c.tunnel.ID != "" && c.tunnel.Name == name { // the one we know: its status (and that it still exists)
		var t cfTunnel
		err := api.call(ctx, http.MethodGet, "/accounts/"+c.account+"/cfd_tunnel/"+c.tunnel.ID, nil, &t)
		var ce *cfError
		switch {
		case errors.As(err, &ce) && ce.Status == 404:
			appLog().Warn("cloudflare: the tunnel is gone; making it again", "tunnel", name)
			c.tunnel, c.ingressAt, c.token = cfTunnel{}, "", ""
		case err != nil:
			return err
		default:
			c.tunnel = t
		}
	}
	if c.tunnel.ID == "" || c.tunnel.Name != name {
		t, created, err := api.tunnel(ctx, c.account, name)
		if err != nil {
			return err
		}
		if created {
			appLog().Info("cloudflare: tunnel created", "tunnel", t.Name, "id", t.ID)
		}
		c.tunnel, c.ingressAt, c.token = t, "", ""
	}
	if c.ingressAt != routerAt {
		if err := api.ingress(ctx, c.account, c.tunnel.ID, "http://"+routerAt); err != nil {
			return err
		}
		c.ingressAt = routerAt
		appLog().Info("cloudflare: ingress set", "tunnel", c.tunnel.Name, "to", routerAt)
	}
	if c.token == "" {
		tok, err := api.tunnelToken(ctx, c.account, c.tunnel.ID)
		if err != nil {
			return err
		}
		if c.connector != nil {
			c.stopConnector() // a new tunnel: the connector starts again with it
		}
		c.token = tok
	}

	target := c.tunnel.ID + ".cfargotunnel.com"
	ours, err := api.records(ctx, c.zoneID, "type=CNAME&content="+url.QueryEscape(target))
	if err != nil {
		return err
	}
	have := map[string]string{} // name → record id
	for _, r := range ours {
		have[r.Name] = r.ID
		// Records from before the comment said which app and since when, or for an
		// app renamed since: the comment follows, once.
		if want := dcpComment(machine, apps[r.Name], r.CreatedOn); slices.Contains(hosts, r.Name) && r.Comment != want {
			if err := api.call(ctx, http.MethodPatch, "/zones/"+c.zoneID+"/dns_records/"+r.ID, map[string]any{"comment": want}, nil); err != nil {
				return err
			}
		}
	}
	var conflicts []string
	for _, h := range hosts {
		if _, ok := have[h]; ok {
			continue
		}
		taken, err := api.records(ctx, c.zoneID, "name="+url.QueryEscape(h))
		if err != nil {
			return err
		}
		if len(taken) == 1 && isDcpRecord(taken[0], machine, "") && strings.HasSuffix(taken[0].Content, ".cfargotunnel.com") {
			// dcp's own record, for a tunnel that was deleted and made again: point it at this one.
			if err := api.call(ctx, http.MethodPatch, "/zones/"+c.zoneID+"/dns_records/"+taken[0].ID, map[string]any{"content": target, "proxied": true, "comment": dcpComment(machine, apps[h], taken[0].CreatedOn)}, nil); err != nil {
				return err
			}
			appLog().Info("cloudflare: DNS record moved to the new tunnel", "host", h)
			continue
		}
		if len(taken) > 0 {
			conflicts = append(conflicts, h)
			continue
		}
		if err := api.addRecord(ctx, c.zoneID, cfRecord{Type: "CNAME", Name: h, Content: target, Proxied: true, TTL: 1, Comment: dcpComment(machine, apps[h], time.Now())}); err != nil {
			return err
		}
		appLog().Info("cloudflare: DNS record added", "host", h)
	}
	for name, id := range have {
		if !slices.Contains(hosts, name) {
			if err := api.deleteRecord(ctx, c.zoneID, id); err != nil {
				return err
			}
			appLog().Info("cloudflare: DNS record removed", "host", name)
		}
	}
	c.hosts = slices.DeleteFunc(slices.Clone(hosts), func(h string) bool { return slices.Contains(conflicts, h) })
	if len(conflicts) > 0 {
		return &cfError{Message: "these hostnames already have DNS records dcp did not make: " + strings.Join(conflicts, ", ") + " (change cloudflareHost, or remove them)"}
	}
	return nil
}

var (
	metricsLine = regexp.MustCompile(`metrics server on ([0-9.]+:[0-9]+)/metrics`)
	versionLine = regexp.MustCompile(`Version ([0-9][0-9.]+)`)
)

// runConnector keeps cloudflared running for the tunnel, restarting it after it
// exits. The token goes in its environment, never on its command line (other
// users can read those). Its log goes to ~/.dcp/logs/cloudflared.log, read on
// the way for its metrics address (the heartbeat) and its version.
func (c *cloudflareShare) runConnector(dir, bin string) error {
	if c.connector != nil {
		select {
		case <-c.exited:
			c.connector, c.metrics, c.beat, c.unready = nil, "", heartbeat{}, time.Time{}
			appLog().Warn("cloudflare: connector exited", "after", time.Since(c.started).Round(time.Second).String())
			c.lastStart = "it exited"
			if time.Since(c.started) < 5*time.Second {
				// It exits as it starts (a bad token, no network): start it again
				// after 2, 4 … 60 seconds, not at every look.
				c.crashes++
				c.nextStart = time.Now().Add(min(time.Duration(1<<min(c.crashes, 6))*time.Second, time.Minute))
			} else {
				c.crashes = 0
			}
		default:
			return nil
		}
	}
	if time.Now().Before(c.nextStart) {
		return fmt.Errorf("cloudflared exits right after it starts (%d times in a row; next try in %s): see ~/.dcp/logs/cloudflared.log", c.crashes, time.Until(c.nextStart).Round(time.Second))
	}
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return err
	}
	logPath := filepath.Join(logs, "cloudflared.log")
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if fi, err := logf.Stat(); err == nil && fi.Size() > 8<<20 {
		_ = logf.Truncate(0)
	}
	cmd := exec.Command(bin, "tunnel", "--no-autoupdate", "--metrics", "127.0.0.1:0", "run")
	cmd.Env = append(os.Environ(), "TUNNEL_TOKEN="+c.token)
	out, err := cmd.StderrPipe()
	if err != nil {
		_ = logf.Close()
		return err
	}
	cmd.Stdout = logf
	if err := cmd.Start(); err != nil {
		_ = logf.Close()
		return fmt.Errorf("cannot start cloudflared: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			_, _ = logf.WriteString(line + "\n")
			if m := metricsLine.FindStringSubmatch(line); m != nil {
				c.mu.Lock()
				c.metrics = m[1]
				c.mu.Unlock()
			}
			if m := versionLine.FindStringSubmatch(line); m != nil {
				c.mu.Lock()
				c.version = m[1]
				c.mu.Unlock()
			}
		}
		_ = cmd.Wait()
		_ = logf.Close()
		close(exited)
	}()
	c.connector, c.exited, c.started = cmd, exited, time.Now()
	appLog().Info("cloudflare: connector started", "tunnel", c.tunnel.Name, "pid", cmd.Process.Pid, "reason", cmpOr(c.lastStart, "sharing on"), "log", logPath)
	return nil
}

// watchNetwork notices the two things that leave cloudflared's connections
// stale: the machine slept (a look far later than the last), or its addresses
// changed (another Wi-Fi, a VPN, Ethernet, a new DHCP lease). Either shortens
// the connector's grace and asks Cloudflare for the tunnel's status again.
// Nothing else needs to follow: the DNS records point at the tunnel, not at an
// IP address, and cloudflared only dials out.
func (c *cloudflareShare) watchNetwork() {
	now := time.Now()
	shook := ""
	if !c.lookedAt.IsZero() && now.Sub(c.lookedAt) > wakeGap {
		shook = "woke from sleep"
	}
	c.lookedAt = now
	if key := networkKey(); key != c.netKey {
		if c.netKey != "" && shook == "" {
			shook = "network changed"
		}
		c.netKey = key
	}
	if shook == "" {
		return
	}
	appLog().Info("cloudflare: "+shook+"; checking the connector", "connected", c.beat.Ready)
	c.shaken, c.shakenBy, c.restarts, c.statusAt = now, shook, 0, time.Time{}
}

// watchConnector restarts a running cloudflared that has had no connection for
// longer than its grace: one that lost its connections and does not get them
// back by itself (stale after sleep or a network change, a hung QUIC session).
// Offline for long, it is restarted less and less often.
func (c *cloudflareShare) watchConnector() {
	if c.connector == nil {
		return
	}
	now := time.Now()
	if c.beat.Ready {
		if !c.unready.IsZero() {
			appLog().Info("cloudflare: connector connected", "connections", c.beat.Connections, "after", now.Sub(c.unready).Round(time.Second).String(), "restarts", c.restarts)
		}
		c.unready, c.restarts = time.Time{}, 0
		return
	}
	if c.unready.IsZero() {
		c.unready = now
	}
	grace := connectorGraceFor(c.restarts, now.Sub(c.shaken) < 2*connectorGrace)
	if now.Sub(c.unready) < grace || now.Sub(c.started) < grace {
		return
	}
	appLog().Warn("cloudflare: connector has no connection; restarting it", "for", now.Sub(c.unready).Round(time.Second).String(), "restarts", c.restarts+1)
	c.stopConnector()
	c.restarts++
	c.lastStart = fmt.Sprintf("no connection for %s", now.Sub(c.unready).Round(time.Second))
	c.unready = time.Time{}
}

// connectorGraceFor is how long a connector without a connection is left to
// reconnect by itself: shorter just after sleep or a network change, doubled by
// each restart in a row that did not help.
func connectorGraceFor(restarts int, shaken bool) time.Duration {
	grace := connectorGrace
	if shaken && restarts == 0 {
		grace = connectorShaken
	}
	return min(grace<<min(restarts, 8), connectorGraceMax)
}

// addressKey is this machine's interface addresses (loopback left out), sorted:
// it changes when the network does.
func addressKey() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && !ip.IP.IsLoopback() && !ip.IP.IsLinkLocalUnicast() {
			out = append(out, ip.String())
		}
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

func (c *cloudflareShare) stopConnector() {
	if c.connector == nil {
		return
	}
	_ = c.connector.Process.Signal(os.Interrupt)
	c.mu.Unlock() // the log reader takes the lock while cloudflared prints its last lines
	select {
	case <-c.exited:
	case <-time.After(5 * time.Second):
		_ = c.connector.Process.Kill()
		<-c.exited
	}
	c.mu.Lock()
	c.connector, c.metrics, c.beat, c.unready = nil, "", heartbeat{}, time.Time{}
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
			mw.Header().Set(dcpErrorHeader, "no-app")
			http.Error(mw, "dcp: no app at this address", http.StatusNotFound) // never lists what runs
		}
		status, ttfb := mw.result()
		m.record(svc.Slug, status, ttfb, mw.bytes, mw.failed)
	})
}

// purgeCloudflare deletes the tunnel dcp-<machine> and every DNS record that
// points at it (dcp cloudflare off --purge).
func purgeCloudflare(ctx context.Context, cfg Config, auth cfAuth) (int, error) {
	api := newCFClient(auth)
	zone, err := api.zone(ctx, cfg.CloudflareZone)
	if err != nil {
		return 0, err
	}
	t, ok, err := api.findTunnel(ctx, zone.Account.ID, "dcp-"+machineLabel())
	if err != nil || !ok {
		return 0, err
	}
	recs, err := api.records(ctx, zone.ID, "type=CNAME")
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, r := range recs {
		if !isDcpRecord(r, machineLabel(), t.ID) {
			continue
		}
		if err := api.deleteRecord(ctx, zone.ID, r.ID); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, api.deleteTunnel(ctx, zone.Account.ID, t.ID)
}

// cleaned is what cleanCloudflare removed from a zone.
type cleaned struct {
	Zone    string   `json:"zone"`
	Records []string `json:"records"`
	Tunnel  string   `json:"tunnel,omitempty"` // deleted: it was in another account than the one sharing now
}

// cleanCloudflare removes this machine's leftovers from zoneName: the DNS
// records dcp made (by their comment, or because they point at its tunnel)
// except keep, and the machine's tunnel in that zone's account unless that is
// keepAccount, the account sharing now. What it removes it logs.
func cleanCloudflare(ctx context.Context, auth cfAuth, zoneName, keepAccount string, keep []string) (cleaned, error) {
	machine := machineLabel()
	out := cleaned{Zone: zoneName, Records: []string{}}
	api := newCFClient(auth)
	zone, err := api.zone(ctx, zoneName)
	if err != nil {
		return out, err
	}
	t, hasTunnel, err := api.findTunnel(ctx, zone.Account.ID, "dcp-"+machine)
	if err != nil {
		return out, err
	}
	recs, err := api.records(ctx, zone.ID, "type=CNAME")
	if err != nil {
		return out, err
	}
	for _, r := range recs {
		if !isDcpRecord(r, machine, t.ID) || slices.Contains(keep, r.Name) {
			continue
		}
		if err := api.deleteRecord(ctx, zone.ID, r.ID); err != nil {
			return out, err
		}
		out.Records = append(out.Records, r.Name)
		appLog().Info("cloudflare: DNS record removed", "host", r.Name, "zone", zoneName)
	}
	if hasTunnel && zone.Account.ID != keepAccount {
		if err := api.deleteTunnel(ctx, zone.Account.ID, t.ID); err != nil {
			return out, err
		}
		out.Tunnel = t.Name
		appLog().Info("cloudflare: tunnel deleted", "tunnel", t.Name, "account", zone.Account.Name)
	}
	return out, nil
}

func cmpOr(s, or string) string {
	if s == "" {
		return or
	}
	return s
}

// cloudflareState is what dcp made in Cloudflare and how it last saw it:
// ~/.dcp/cloudflare.json (this user's only: it names the account and email),
// written when it changes and at least every 30 seconds while sharing, for
// dcp status, dcp cloudflare, the dashboard and the desktop app.
type cloudflareState struct {
	Zone        string    `json:"zone"`
	ZoneID      string    `json:"zoneId,omitempty"`
	Account     string    `json:"account,omitempty"`
	AccountName string    `json:"accountName,omitempty"`
	Tunnel      string    `json:"tunnel,omitempty"`
	TunnelID    string    `json:"tunnelId,omitempty"`
	Status      string    `json:"status,omitempty"` // healthy, degraded, inactive, down (Cloudflare's view)
	Colos       []string  `json:"colos,omitempty"`  // the data centres its connections end at
	Ingress     string    `json:"ingress,omitempty"`
	Records     []string  `json:"records"` // the hostnames of dcp's DNS records
	Credentials string    `json:"credentials"`
	Token       tokenInfo `json:"token,omitzero"`
	Connector   connector `json:"connector,omitzero"`
	APICalls    int       `json:"apiCalls"` // in the last 5 minutes, by this proxy
	APILimit    int       `json:"apiLimit"`
	PausedUntil time.Time `json:"pausedUntil,omitzero"` // Cloudflare asked dcp to slow down
	SyncedAt    time.Time `json:"syncedAt,omitzero"`
	NextSyncAt  time.Time `json:"nextSyncAt,omitzero"`
	LastError   string    `json:"lastError,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// connector is cloudflared on this machine.
type connector struct {
	PID       int       `json:"pid,omitempty"`
	Version   string    `json:"version,omitempty"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	Heartbeat heartbeat `json:"heartbeat,omitzero"`
	Started   string    `json:"started,omitempty"`  // why it last (re)started: it exited, no connection for 1m30s, woke from sleep, network changed
	Restarts  int       `json:"restarts,omitempty"` // restarts in a row that have not connected yet
	Unready   time.Time `json:"unready,omitzero"`   // since when it has had no connection
	Shaken    time.Time `json:"shaken,omitzero"`    // the last sleep or network change
	ShakenBy  string    `json:"shakenBy,omitempty"` // woke from sleep, network changed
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

// record keeps the share's view in cloudflare.json: now when something
// changed (a problem), else at most every 30 seconds.
func (c *cloudflareShare) record(dir, zone string, auth cfAuth, now bool) {
	if !now && time.Since(c.written) < 30*time.Second {
		return
	}
	c.written = time.Now()
	calls, paused := cfCalls()
	st := cloudflareState{
		Zone: zone, ZoneID: c.zoneID, Account: c.account, AccountName: c.accName,
		Tunnel: c.tunnel.Name, TunnelID: c.tunnel.ID, Status: c.tunnel.Status, Colos: c.tunnel.colos(), Ingress: c.ingressAt,
		Records: slices.Clone(c.hosts), Credentials: auth.kind(), Token: c.tokenInfo,
		APICalls: calls, APILimit: cfBudget.limit, PausedUntil: paused, LastError: c.problem, UpdatedAt: time.Now(),
	}
	if !auth.ok() {
		st.Credentials = "missing"
	}
	if !c.synced.IsZero() {
		st.SyncedAt, st.NextSyncAt = c.synced, c.synced.Add(cloudflareSync)
	}
	if c.connector != nil {
		st.Connector = connector{PID: c.connector.Process.Pid, Version: c.version, StartedAt: c.started, Heartbeat: c.beat, Started: c.lastStart, Restarts: c.restarts, Unready: c.unready, Shaken: c.shaken, ShakenBy: c.shakenBy}
	}
	if st.Records == nil {
		st.Records = []string{}
	}
	saveCloudflareState(dir, st)
}

// resync makes the next look sync with Cloudflare at once (dcp reload, dcp
// cloudflare sync), the token's status included.
func (c *cloudflareShare) resync() {
	c.mu.Lock()
	c.key, c.tried, c.tokenAt = "", time.Time{}, time.Time{}
	c.mu.Unlock()
}
