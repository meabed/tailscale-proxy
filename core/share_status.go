package core

import (
	"fmt"
	"os"
	"time"
)

// Sharing online as every surface shows it (the dashboard, dcp status, dcp
// doctor, the desktop app): per provider, whether the config turns it on,
// whether it is online, and otherwise why not with the one step that fixes it.

// providerStatus is one provider's share.
type providerStatus struct {
	Name    string `json:"name"`             // tailscale, cloudflare
	On      bool   `json:"on"`               // the config turns it on
	Online  bool   `json:"online"`           // its links work now
	Access  string `json:"access,omitempty"` // public (anyone with a link) or tailnet
	Base    string `json:"base,omitempty"`   // https://bigfoot.tail1234.ts.net, https://*-bigfoot.example.com
	Detail  string `json:"detail,omitempty"`
	Apps    int    `json:"apps"`
	Problem string `json:"problem,omitempty"` // why it is not online
	Fix     string `json:"fix,omitempty"`     // a command, or a page (https://…)
	Docs    string `json:"docs,omitempty"`    // the docs section that explains it
	Enable  string `json:"enable,omitempty"`  // the command that turns it on (when off)

	// Cloudflare: what dcp made there and how it was last seen (cloudflare.json).
	Credentials string    `json:"credentials,omitempty"` // saved, from the environment, or missing
	Zone        string    `json:"zone,omitempty"`
	Tunnel      string    `json:"tunnel,omitempty"` // dcp-<machine>: healthy, 4 connections
	Records     []string  `json:"records,omitempty"`
	SyncedAt    time.Time `json:"syncedAt,omitzero"`
	Colos       []string  `json:"colos,omitempty"`      // the Cloudflare data centres the tunnel's connections end at
	Heartbeat   heartbeat `json:"heartbeat,omitzero"`   // cloudflared's own readiness, checked on this machine
	APICalls    int       `json:"apiCalls,omitempty"`   // Cloudflare API calls in the last 5 minutes
	APILimit    int       `json:"apiLimit,omitempty"`   // dcp's own budget for them
	PausedUntil time.Time `json:"pausedUntil,omitzero"` // Cloudflare asked dcp to slow down until then
}

// shareStatus is sharing online, per provider.
type shareStatus struct {
	Tailscale  providerStatus `json:"tailscale"`
	Cloudflare providerStatus `json:"cloudflare"`
}

// List is the providers in the order every surface shows them.
func (s shareStatus) List() []providerStatus { return []providerStatus{s.Tailscale, s.Cloudflare} }

// ok reports whether every provider that is on is online.
func (s shareStatus) ok() bool {
	for _, p := range s.List() {
		if p.On && !p.Online {
			return false
		}
	}
	return true
}

// readShareStatus is sharing online now, from the config and online.json.
func readShareStatus(dir string) shareStatus {
	cfg, _, _, _ := LoadConfig()
	st, sharing := readOnline(dir)
	_, proxyRunning := runningProxy(dir)
	of := func(name string, on bool, ps *providerState, enable string) providerStatus {
		p := providerStatus{Name: name, On: on, Docs: docsShare + "#" + name}
		switch {
		case !on:
			p.Enable = enable
		case sharing && ps != nil:
			p.Online, p.Base, p.Detail, p.Apps, p.Problem, p.Fix = ps.Problem == "", ps.Base, ps.Detail, len(ps.Apps), ps.Problem, ps.Fix
			if ps.Docs != "" {
				p.Docs = ps.Docs
			}
		case !proxyRunning && name == providerCloudflare:
			p.Problem, p.Fix, p.Docs = "the local HTTPS proxy runs the tunnel, and it is not running", "dcp service install", docsSite+"/installation"
		case !proxyRunning:
			p.Problem, p.Fix, p.Docs = "nothing shares: the local HTTPS proxy is not running", "dcp service install (or dcp start in a terminal)", docsSite+"/installation"
		default:
			p.Detail = "starting"
		}
		return p
	}
	out := shareStatus{
		Tailscale:  of(providerTailscale, cfg.Tailscale, st.Tailscale, "dcp tailscale on"),
		Cloudflare: of(providerCloudflare, cfg.Cloudflare, st.Cloudflare, cloudflareEnable(cfg)),
	}
	out.Tailscale.Access = "public"
	if cfg.Private {
		out.Tailscale.Access = "tailnet"
	}
	if st.Tailscale != nil && st.Tailscale.Mode == "serve" {
		out.Tailscale.Access = "tailnet"
	}
	if cfg.Cloudflare {
		out.Cloudflare.Access = "public"
	}
	cf := &out.Cloudflare
	cf.Zone = cfg.CloudflareZone
	switch auth := cloudflareAuth(dir); {
	case !auth.ok():
		cf.Credentials = "missing"
	case authFrom(os.Getenv).ok():
		cf.Credentials = auth.kind() + ", from the environment"
	default:
		cf.Credentials = auth.kind() + ", saved in " + secretsPath(dir)
	}
	if st, ok := loadCloudflareState(dir); ok && st.Zone == cfg.CloudflareZone {
		cf.Records, cf.SyncedAt, cf.Colos, cf.Heartbeat = st.Records, st.SyncedAt, st.Colos, st.Connector.Heartbeat
		cf.APICalls, cf.APILimit = st.APICalls, st.APILimit
		if st.PausedUntil.After(time.Now()) {
			cf.PausedUntil = st.PausedUntil
		}
		if st.Tunnel != "" {
			cf.Tunnel = fmt.Sprintf("%s: %s", st.Tunnel, cmpOr(st.Status, "connecting"))
			if hb := st.Connector.Heartbeat; hb.Ready {
				cf.Tunnel += fmt.Sprintf(", %d connections", hb.Connections)
			}
		}
	}
	if cf.On && cf.Credentials == "missing" { // the first thing to fix
		cf.Problem, cf.Fix, cf.Docs = "no Cloudflare credentials", "dcp cloudflare on --env-file <file with CLOUDFLARE_API_TOKEN>", docsCloudflareToken
	}
	return out
}

// cloudflareEnable is the command that turns Cloudflare sharing on: with the
// saved zone, or the first-time setup.
func cloudflareEnable(cfg Config) string {
	if cfg.CloudflareZone != "" {
		return "dcp cloudflare on"
	}
	return "dcp cloudflare on --zone example.com --env-file .env"
}
