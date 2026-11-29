package core

// dcp status (everything at a glance), dcp tailscale and dcp cloudflare (one
// provider in detail, and switching it), as text for people and --json for
// scripts and agents. See share_cmd.go for the conventions every command keeps.

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

func providerUsage() {
	fmt.Fprint(os.Stderr, `Usage:
  dcp status [--json] [--watch]          everything at a glance; exit 1 when something needs a fix
  dcp tailscale [status] [--json]        Tailscale in detail: the machine, its entry, every link
  dcp tailscale on [--tailnet|--public] [--https-port 443]
  dcp tailscale off
  dcp cloudflare [status] [--json]       Cloudflare in detail: credentials, tunnel, connector, DNS, API use
  dcp cloudflare on [--zone example.com] [--env-file .env | --token-stdin] [--host '{app}-{machine}']
  dcp cloudflare sync                    now, instead of within 5 minutes
  dcp cloudflare off [--purge] [--forget]   --purge deletes the tunnel and its DNS records; --forget the credentials
  dcp cloudflare on --zone other.com      move: the links come up under other.com, then dcp's records leave the old zone
  dcp cloudflare clean [--zone example.com] [--json]   remove this machine's leftover records (and its tunnel in another account)
  dcp check [--json]                     open every link from the outside: DNS, certificate, answer

Sharing is on by default through Tailscale. Cloudflare signs in with an API token (user or
account token: `+tokenPermission+`, made at `+tokenPage+`)
or the legacy Global API Key with its email. Help: `+docsShare+`
`)
}

// ------------------------------------------------------------------ helpers

// row prints "  key          value" lines, the value's next lines indented under it.
func row(key, value string) {
	lines := strings.Split(value, "\n")
	fmt.Printf("  %s %s\n", paint(dim, fmt.Sprintf("%-12s", key)), lines[0])
	for _, l := range lines[1:] {
		fmt.Printf("  %-12s %s\n", "", l)
	}
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return shortDuration(time.Since(t)) + " ago"
}

// headline is a provider's state in one line: ✓ online · …, ✗ not online, off.
func headline(p providerStatus) string {
	switch {
	case !p.On:
		return "off · " + p.Enable + " turns it on"
	case p.Online:
		who := "anyone with a link"
		if p.Access == "tailnet" {
			who = "your tailnet only"
		}
		return fmt.Sprintf("✓ online · %s · %s · %s", p.Base, who, plural(p.Apps, "app"))
	case p.Problem != "":
		return "✗ not online · " + p.Problem
	}
	return "… starting"
}

// fixLines are a problem's fix and help, for the detailed views.
func fixLines(p providerStatus) {
	if p.On && !p.Online && p.Problem != "" {
		row("fix", p.Fix)
		row("help", p.Docs)
	}
}

func asJSONArg(argv []string) (bool, []string) {
	j := slices.Contains(argv, "--json")
	return j, slices.DeleteFunc(slices.Clone(argv), func(a string) bool { return a == "--json" })
}

func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

// ------------------------------------------------------------------ dcp tailscale

// tailscaleInfo is Tailscale on this machine, as dcp tailscale shows it.
type tailscaleInfo struct {
	Installed   bool   `json:"installed"`
	Version     string `json:"version,omitempty"`
	State       string `json:"state,omitempty"` // Running, NeedsLogin, Stopped
	Machine     string `json:"machine,omitempty"`
	Tailnet     string `json:"tailnet,omitempty"`
	MagicDNS    bool   `json:"magicDNS"`        // in the tailnet
	AcceptDNS   *bool  `json:"acceptDNS"`       // this machine uses it (nil: unknown)
	HTTPSCerts  bool   `json:"httpsCerts"`      // the tailnet issues *.ts.net certificates
	Funnel      bool   `json:"funnel"`          // this machine may use Funnel
	Entry       string `json:"entry,omitempty"` // the Serve/Funnel handler for "/" on the HTTPS port
	EntryFunnel bool   `json:"entryFunnel"`     // and whether it is public
	EntryIsDcp  bool   `json:"entryIsDcp"`      // it points at dcp
}

func readTailscaleInfo(cfg Config) tailscaleInfo {
	var ti tailscaleInfo
	r := execRunner{}
	out, _, err := r.Run("tailscale", "status", "--json")
	if err != nil {
		if _, _, verr := r.Run("tailscale", "version"); verr != nil {
			return ti
		}
	}
	ti.Installed = true
	var s struct {
		Version        string `json:"Version"`
		BackendState   string `json:"BackendState"`
		CertDomains    []string
		CurrentTailnet struct {
			Name            string `json:"Name"`
			MagicDNSSuffix  string `json:"MagicDNSSuffix"`
			MagicDNSEnabled bool   `json:"MagicDNSEnabled"`
		} `json:"CurrentTailnet"`
		Self struct {
			DNSName string         `json:"DNSName"`
			CapMap  map[string]any `json:"CapMap"`
		} `json:"Self"`
	}
	if json.Unmarshal([]byte(out), &s) == nil {
		ti.Version, ti.State = strings.SplitN(s.Version, "-", 2)[0], s.BackendState
		ti.Machine, ti.Tailnet = strings.TrimSuffix(s.Self.DNSName, "."), s.CurrentTailnet.MagicDNSSuffix
		ti.MagicDNS, ti.HTTPSCerts = s.CurrentTailnet.MagicDNSEnabled, len(s.CertDomains) > 0
		for k := range s.Self.CapMap {
			if strings.HasSuffix(k, "/funnel") || k == "funnel" {
				ti.Funnel = true
			}
		}
	}
	if on, known := acceptDNSEnabled(r); known {
		ti.AcceptDNS = &on
	}
	if sc, err := readServeConfig(r); err == nil && ti.Machine != "" {
		host := fmt.Sprintf("%s:%d", ti.Machine, cfg.HTTPSPort)
		ti.Entry = sc.Web[host].Handlers["/"].Proxy
		ti.EntryFunnel, ti.EntryIsDcp = sc.AllowFunnel[host], pointsAtDcp(ti.Entry, cfg.Port)
	}
	return ti
}

func cmdTailscale(argv []string) int {
	asJSON, argv := asJSONArg(argv)
	if len(argv) > 0 && argv[0] != "status" {
		if argv[0] == "-h" || argv[0] == "--help" || argv[0] == "help" {
			providerUsage()
			return 0
		}
		return tailscaleSet(argv[0], argv[1:], asJSON)
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cfg, _, _, _ := LoadConfig()
	p := readShareStatus(dir).Tailscale
	ti := readTailscaleInfo(cfg)
	links := map[string]string{
		"machines": "https://login.tailscale.com/admin/machines",
		"dns":      "https://login.tailscale.com/admin/dns",
		"access":   "https://login.tailscale.com/admin/acls/file",
		"dcp":      docsShare + "#tailscale",
		"funnel":   "https://tailscale.com/kb/1223/funnel",
		"serve":    "https://tailscale.com/kb/1312/serve",
	}
	if asJSON {
		printJSON(map[string]any{"status": p, "tailscale": ti, "links": links})
	} else {
		fmt.Println("Tailscale  " + headline(p))
		fmt.Println()
		switch {
		case !ti.Installed:
			row("tailscale", "not installed: https://tailscale.com/download")
		default:
			row("tailscale", fmt.Sprintf("%s · %s · %s", ti.Version, cmpOr(ti.State, "unknown"), cmpOr(ti.Machine, "no name yet")))
			dns := "off in the tailnet: turn it on at " + links["dns"]
			if ti.MagicDNS {
				dns = "on in the tailnet (" + ti.Tailnet + ")"
				if ti.AcceptDNS != nil && !*ti.AcceptDNS {
					dns += "; this machine does not use it, so *.ts.net names don't resolve here (tailscale set --accept-dns=true)"
				}
			}
			row("MagicDNS", dns)
			row("HTTPS certs", map[bool]string{true: "on", false: "off: turn on HTTPS Certificates at " + links["dns"]}[ti.HTTPSCerts])
			row("Funnel", map[bool]string{true: "allowed on this machine", false: "not allowed (only Serve works): allow it in " + links["access"] + " (nodeAttrs funnel)"}[ti.Funnel])
			switch {
			case ti.Entry == "":
				row("entry", "none on port "+fmt.Sprint(cfg.HTTPSPort))
			default:
				who := "Serve, your tailnet"
				if ti.EntryFunnel {
					who = "Funnel, public"
				}
				owner := "dcp's"
				if !ti.EntryIsDcp {
					owner = "not dcp's"
				}
				row("entry", fmt.Sprintf(":%d → %s (%s, %s)", cfg.HTTPSPort, strings.TrimPrefix(ti.Entry, "http://"), who, owner))
			}
		}
		fixLines(p)
		if p.Online {
			if lines := providerLinks(providerTailscale); lines != "" {
				row("links", lines)
			}
		}
		fmt.Println()
		row("admin", "machines "+links["machines"]+"\nDNS "+links["dns"]+"\naccess "+links["access"])
		row("guides", "dcp "+links["dcp"]+"\nFunnel "+links["funnel"]+"\nServe "+links["serve"])
		row("commands", "dcp tailscale on --tailnet | --public · dcp tailscale off · dcp check")
	}
	if p.On && !p.Online {
		return 1
	}
	return 0
}

// ------------------------------------------------------------------ dcp cloudflare

func cmdCloudflare(argv []string) int {
	asJSON, argv := asJSONArg(argv)
	if len(argv) > 0 && argv[0] != "status" {
		if argv[0] == "-h" || argv[0] == "--help" || argv[0] == "help" {
			providerUsage()
			return 0
		}
		return cloudflareSet(argv[0], argv[1:], asJSON)
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cfg, _, _, _ := LoadConfig()
	p := readShareStatus(dir).Cloudflare
	st, _ := loadCloudflareState(dir)
	links := map[string]string{
		"tokens":  tokenPage,
		"dcp":     docsCloudflare,
		"token":   docsCloudflareToken,
		"tunnels": "https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/",
		"apiKeys": "https://developers.cloudflare.com/fundamentals/api/get-started/create-token/",
	}
	if st.Account != "" {
		links["dns"] = "https://dash.cloudflare.com/" + st.Account + "/" + st.Zone + "/dns/records"
		links["dashboard"] = "https://one.dash.cloudflare.com/" + st.Account + "/networks/tunnels"
	}
	if asJSON {
		printJSON(map[string]any{"status": p, "cloudflare": st, "links": links})
	} else {
		fmt.Println("Cloudflare  " + headline(p))
		fmt.Println()
		cred := p.Credentials
		if strings.Contains(cred, "Global API Key") {
			cred += "\nCloudflare advises an API token instead: dcp cloudflare on --env-file <file with CLOUDFLARE_API_TOKEN>"
		}
		row("credentials", cred)
		if st.Token.Status != "" {
			row("token", st.Token.describe())
		}
		if cfg.CloudflareZone != "" {
			z := cfg.CloudflareZone
			if st.AccountName != "" {
				z += " · account " + st.AccountName
			}
			row("zone", z)
			if lines := providerLinks(providerCloudflare); lines != "" {
				row("links", lines)
			} else {
				row("links", "https://"+strings.NewReplacer("{app}", "<app>", "{machine}", machineLabel()).Replace(cmpOr(cfg.CloudflareHost, "{app}-{machine}"))+"."+cfg.CloudflareZone+" (none running yet)")
			}
		}
		if st.Tunnel != "" {
			t := fmt.Sprintf("%s · %s", st.Tunnel, cmpOr(st.Status, "connecting"))
			if len(st.Colos) > 0 {
				t += " · " + strings.Join(st.Colos, ", ")
			}
			row("tunnel", t+" · id "+st.TunnelID)
		}
		if c := st.Connector; c.PID != 0 {
			hb := "not checked yet"
			switch {
			case c.Heartbeat.Ready:
				hb = fmt.Sprintf("ready, %d connections, %s", c.Heartbeat.Connections, ago(c.Heartbeat.CheckedAt))
			case !c.Heartbeat.CheckedAt.IsZero():
				hb = "not ready (" + cmpOr(c.Heartbeat.Error, "no connections") + "), " + ago(c.Heartbeat.CheckedAt)
			}
			if !c.Heartbeat.Ready && !c.Unready.IsZero() {
				hb += fmt.Sprintf("\nno connection for %s: dcp restarts it if cloudflared does not reconnect by itself", shortDuration(time.Since(c.Unready)))
			}
			started := ""
			if c.Started != "" {
				started = "\nlast restart: " + c.Started
				if c.Restarts > 1 {
					started += fmt.Sprintf(" (%d in a row, waiting longer each time)", c.Restarts)
				}
			}
			if !c.Shaken.IsZero() {
				started += "\nnetwork: " + c.ShakenBy + " " + ago(c.Shaken) + "; the links stay the same (DNS points at the tunnel, not an IP address)"
			}
			row("connector", fmt.Sprintf("cloudflared %s · pid %d · up %s\nheartbeat: %s%s\nlog: ~/.dcp/logs/cloudflared.log", cmpOr(c.Version, "?"), c.PID, shortDuration(time.Since(c.StartedAt)), hb, started))
		}
		if len(st.Records) > 0 {
			row("DNS", fmt.Sprintf("%s in %s, each a CNAME to the tunnel, commented \"dcp %s · <app> · <day>\"", plural(len(st.Records), "record"), st.Zone, machineLabel()))
		}
		if !st.SyncedAt.IsZero() {
			sync := "synced " + ago(st.SyncedAt) + ", next in " + shortDuration(max(0, time.Until(st.NextSyncAt)))
			api := fmt.Sprintf("%d of %d calls in the last 5 minutes (Cloudflare allows 1200 per user)", st.APICalls, st.APILimit)
			if time.Now().Before(st.PausedUntil) {
				api += "\nrate-limited by Cloudflare: waits until " + st.PausedUntil.Format("15:04:05")
			}
			row("sync", sync)
			row("API", api)
		}
		if st.LastError != "" && !p.Online {
			row("last error", st.LastError)
		}
		fixLines(p)
		fmt.Println()
		if links["dns"] != "" {
			row("dashboard", "DNS "+links["dns"]+"\ntunnels "+links["dashboard"])
		}
		row("guides", "dcp "+links["dcp"]+"\ncredentials "+links["token"]+"\nAPI tokens "+links["apiKeys"]+"\nCloudflare Tunnel "+links["tunnels"])
		if p.On {
			row("commands", "dcp cloudflare sync · dcp cloudflare on --zone <another> (move) · dcp cloudflare clean · dcp cloudflare off [--purge] [--forget] · dcp check")
		} else {
			row("commands", p.Enable)
		}
	}
	if p.On && !p.Online {
		return 1
	}
	return 0
}

// ------------------------------------------------------------------ dcp status

// overview is everything at a glance, for dcp status --json.
type overview struct {
	Version   string           `json:"version"`
	Machine   string           `json:"machine"`
	Local     localOverview    `json:"local"`
	Providers []providerStatus `json:"providers"`
	Apps      []appOverview    `json:"apps"`
	Problems  []problem        `json:"problems"`
}

type localOverview struct {
	Running   bool   `json:"running"`
	Version   string `json:"version,omitempty"`
	PID       int    `json:"pid,omitempty"`
	Up        string `json:"up,omitempty"`
	Dashboard string `json:"dashboard,omitempty"`
}

type appOverview struct {
	Name  string             `json:"name"`
	Port  int                `json:"port"`
	PID   int                `json:"pid,omitempty"`
	Dir   string             `json:"dir,omitempty"`
	State string             `json:"state"` // up, exited
	Links map[string]appLink `json:"links"` // local, tailscale, cloudflare: each URL as it is, with its state
}

// appLink is one of an app's links, ready to open or copy.
type appLink struct {
	URL    string `json:"url"`
	State  string `json:"state"` // up, exited (local); online, not shared (online)
	Public bool   `json:"public,omitempty"`
}

// providerLinks is every app's link through provider, one "name  url" line
// each (its state when it is not online), names aligned.
func providerLinks(provider string) string {
	rows, _, err := linkRows("")
	if err != nil {
		return ""
	}
	w := 0
	for _, r := range rows {
		if r.Provider == provider {
			w = max(w, len(r.Name))
		}
	}
	var lines []string
	for _, r := range rows {
		if r.Provider != provider {
			continue
		}
		line := fmt.Sprintf("%-*s  %s", w, r.Name, r.URL)
		if r.State != "online" {
			line += "  (" + r.State + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

type problem struct {
	What string `json:"what"`
	Fix  string `json:"fix"`
	Docs string `json:"docs,omitempty"`
}

func readOverview(dir string) overview {
	ov := overview{Version: Version, Machine: machineLabel(), Apps: []appOverview{}, Problems: []problem{}}
	if st, ok := runningProxy(dir); ok {
		ov.Local = localOverview{Running: true, Version: st.Version, PID: st.Worker, Up: shortDuration(time.Since(st.Started)), Dashboard: boardNote("%s")}
	} else {
		ov.Problems = append(ov.Problems, problem{"the local HTTPS proxy is not running: no https://<name>.localhost, no sharing", "dcp service install", docsSite + "/installation"})
	}
	ss := readShareStatus(dir)
	ov.Providers = ss.List()
	for _, p := range ov.Providers {
		if p.On && !p.Online && p.Problem != "" && ov.Local.Running {
			ov.Problems = append(ov.Problems, problem{p.Name + ": " + p.Problem, p.Fix, p.Docs})
		}
	}
	rows, _, _ := linkRows("")
	byName := map[string]int{}
	for _, r := range rows {
		i, ok := byName[r.Name]
		if !ok {
			ov.Apps = append(ov.Apps, appOverview{Name: r.Name, Port: r.Port, PID: r.PID, Dir: r.Dir, Links: map[string]appLink{}})
			i = len(ov.Apps) - 1
			byName[r.Name] = i
		}
		if r.Provider == "local" {
			ov.Apps[i].State = r.State
		}
		ov.Apps[i].Links[r.Provider] = appLink{URL: r.URL, State: r.State, Public: r.Public}
	}
	return ov
}

func (ov overview) print() {
	fmt.Printf("%s %s\n\n", paint(bold, "dcp "+ov.Version), paint(dim, "on "+cmpOr(ov.Machine, "this machine")))

	// What serves: the local proxy and each provider, with what is wrong and its fix right under it.
	var pt table
	if ov.Local.Running {
		pt.add(cl("Local HTTPS", bold), cl("✓ running", green), cl(fmt.Sprintf("dcp %s · pid %d · up %s · %s", ov.Local.Version, ov.Local.PID, ov.Local.Up, cmpOr(ov.Local.Dashboard, "no dashboard")), plain))
	} else {
		pt.add(cl("Local HTTPS", bold), cl("✗ not running", red), cl("fix: dcp service install", plain))
	}
	for _, p := range ov.Providers {
		name := map[string]string{providerTailscale: "Tailscale", providerCloudflare: "Cloudflare"}[p.Name]
		state, detail := providerCells(p)
		pt.add(cl(name, bold), state, cl(detail, plain))
		if p.On && !p.Online && p.Problem != "" {
			pt.add(cl("", plain), cl("", plain), cl("fix:  "+p.Fix, amber))
			if p.Docs != "" {
				pt.add(cl("", plain), cl("", plain), cl("help: "+p.Docs, dim))
			}
		}
	}
	pt.print("  ")
	fmt.Println()

	// Each app and every link it has, one per line: open or copy it as it is.
	if len(ov.Apps) == 0 {
		fmt.Println("  " + paint(dim, "No apps yet: start a dev server as usual, and it shows up here in a few seconds."))
	} else {
		at := table{head: []string{fmt.Sprintf("APPS (%d)", len(ov.Apps)), "PORT", "LINK", "URL"}}
		for _, a := range ov.Apps {
			at.gap()
			nameTone := bold
			if a.State == "exited" {
				nameTone = dim
			}
			first := true
			for _, p := range []string{"local", providerTailscale, providerCloudflare} {
				l, ok := a.Links[p]
				if !ok {
					continue
				}
				url := l.URL
				if l.State != "up" && l.State != "online" {
					url += "  (" + l.State + ")"
				}
				name, port := cl("", plain), cl("", plain)
				if first {
					name, port = cl(a.Name, nameTone), cl(fmt.Sprint(a.Port), dim)
					first = false
				}
				at.add(name, port, cl(p, dim), cl(url, linkTone(p, l.State)))
			}
		}
		at.print("  ")
	}
	fmt.Println()

	var nt table
	if len(ov.Problems) == 0 {
		nt.add(cl("Next", dim), cl("nothing to fix", green))
	}
	for i, p := range ov.Problems {
		label := ""
		if i == 0 {
			label = "Next"
		}
		nt.add(cl(label, dim), cl("✗ "+p.What, red))
		nt.add(cl("", plain), cl("fix:  "+p.Fix, amber))
		if p.Docs != "" {
			nt.add(cl("", plain), cl("help: "+p.Docs, dim))
		}
	}
	nt.add(cl("More", dim), cl("dcp ls · dcp tailscale · dcp cloudflare · dcp check · dcp doctor · dcp logs -f", dim))
	nt.print("  ")
}

// providerCells is a provider's state, coloured, and the rest of its line.
func providerCells(p providerStatus) (cell, string) {
	switch {
	case !p.On:
		return cl("off", dim), "turn it on: " + p.Enable
	case p.Online:
		who := "anyone with a link"
		if p.Access == "tailnet" {
			who = "your tailnet only"
		}
		d := fmt.Sprintf("%s · %s · %s", who, plural(p.Apps, "app"), p.Base)
		if p.Name == providerCloudflare && p.Tunnel != "" {
			d += " · tunnel " + p.Tunnel
		}
		return cl("✓ online", green), d
	case p.Problem != "":
		return cl("✗ not online", red), p.Problem
	}
	return cl("… starting", amber), ""
}

func cmdStatus(argv []string) int {
	asJSON, argv := asJSONArg(argv)
	watch := slices.Contains(argv, "--watch")
	for _, a := range argv {
		if a != "--watch" {
			if a == "-h" || a == "--help" {
				providerUsage()
				return 0
			}
			fmt.Fprintln(os.Stderr, "usage: dcp status [--json] [--watch]")
			return 2
		}
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !watch {
		ov := readOverview(dir)
		if asJSON {
			printJSON(ov)
		} else {
			ov.print()
		}
		if len(ov.Problems) > 0 {
			return 1
		}
		return 0
	}
	// --watch: again every 2 seconds; a terminal redraws, a pipe gets each change once.
	tty := stdinIsTerminal()
	last := ""
	for {
		ov := readOverview(dir)
		b, _ := json.Marshal(ov)
		if state := string(b); state != last || tty {
			last = state
			if tty {
				fmt.Print("\033[H\033[2J")
			}
			if asJSON {
				fmt.Println(state)
			} else {
				ov.print()
				if tty {
					fmt.Printf("\n(watching: every 2s, %s; Ctrl-C ends it)\n", time.Now().Format("15:04:05"))
				} else {
					fmt.Println("---")
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
}
