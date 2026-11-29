package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/meabed/dev-code-proxy/core"
)

// rows is the whole tray menu: sharing online per provider, this machine's
// apps with every link, settings, and the app itself.
func (u *ui) rows(pv []core.Provider) []row {
	u.mu.Lock()
	cfg, health, update, local, online, busy := u.cfg, u.health, u.update, u.local, u.online, u.busy
	u.mu.Unlock()

	rows := u.problemRows(pv, local)
	rows = append(rows, u.sharingRows(pv, cfg, health, busy)...)
	if !local.Proxy.Running { // the app shares by itself: its apps are not in the local list
		rows = append(rows, line())
		rows = append(rows, u.ownShareRows(pv[0], online)...)
	}
	rows = append(rows, line())
	rows = append(rows, u.localRows(local, cfg)...)
	rows = append(rows, line(), u.settingsRows(cfg))
	if update.Newer {
		rows = append(rows, action("Update Available: "+update.Latest+"…", u.showUpdate).withIcon(dotAmber))
	} else {
		rows = append(rows, action("Check for Updates…", u.checkUpdate))
	}
	rows = append(rows,
		u.helpRows(),
		action("About "+appName, u.about),
		line(),
		action("Quit "+appName, u.quit).withAccel("CmdOrCtrl+Q"),
	)
	return rows
}

// sharingRows: one row per provider, its state at a glance, and a submenu to
// switch it, fix it or read about it.
func (u *ui) sharingRows(pv []core.Provider, cfg core.Config, health core.TailscaleHealth, busy string) []row {
	rows := []row{heading("Sharing online")}
	for _, p := range pv {
		title := map[string]string{"tailscale": "Tailscale", "cloudflare": "Cloudflare"}[p.Name]
		var label string
		var dot []byte
		switch {
		case p.Name == "tailscale" && !health.Installed && health.Detail != "":
			label, dot = "not installed", dotRed
		case p.Name == "tailscale" && busy != "":
			label, dot = strings.TrimSuffix(strings.ToLower(busy), "…")+"…", dotAmber
		case !p.On:
			label, dot = "off", dotGray
		case p.Online:
			label, dot = modeName(!p.Public)+" · "+plural(len(p.Apps), "app"), dotGreen
		case p.Problem != "":
			label, dot = "not online", dotRed
		default:
			label, dot = "starting…", dotAmber
		}
		sub := []row{}
		if p.Online && p.Base != "" {
			base := p.Base
			if strings.Contains(base, "<app>") { // a pattern, not a link: each app's own link is in its submenu
				sub = append(sub, info("Links "+base))
			} else {
				sub = append(sub, action(base, func() { u.copy(base) }).withTip("Copy"))
			}
		}
		if p.Detail != "" {
			sub = append(sub, info(p.Detail))
		}
		if p.Name == "cloudflare" && p.Tunnel != "" {
			tunnel := "Tunnel " + p.Tunnel
			if len(p.Colos) > 0 {
				tunnel += " (" + strings.Join(p.Colos, ", ") + ")"
			}
			sub = append(sub, info(clip(tunnel, 70)).withTip(tunnel))
		}
		if p.Name == "cloudflare" && !p.CheckedAt.IsZero() {
			beat := "Heartbeat: not ready"
			if p.Ready {
				beat = "Heartbeat: ready, " + plural(p.Connections, "connection")
			}
			sub = append(sub, info(beat+" · "+ago(p.CheckedAt)).withIcon(map[bool][]byte{true: dotGreen, false: dotAmber}[p.Ready]).withTip("cloudflared's own readiness, checked on this Mac"))
		}
		if p.Name == "cloudflare" && p.APILimit > 0 {
			api := "Cloudflare API: " + strconv.Itoa(p.APICalls) + " of " + strconv.Itoa(p.APILimit) + " calls in 5 min"
			if !p.PausedUntil.IsZero() && time.Until(p.PausedUntil) > 0 {
				api += " · paused " + time.Until(p.PausedUntil).Round(time.Second).String()
			}
			sub = append(sub, info(api).withTip("dcp spends few calls: it caches what it made and changes only what changed"))
		}
		if p.Name == "cloudflare" && (p.On || p.Zone != "") {
			sub = append(sub, info("Credentials: "+clip(p.Credentials, 60)).withTip(p.Credentials))
			if p.Zone != "" {
				synced := ""
				if !p.SyncedAt.IsZero() {
					synced = " · synced " + ago(p.SyncedAt)
				}
				sub = append(sub, info("Zone "+p.Zone+" · "+plural(p.Records, "DNS record")+synced))
			}
		}
		if p.On && !p.Online && p.Problem != "" {
			sub = append(sub, info(clip(p.Problem, 70)).withTip(p.Problem))
			fix := p.Fix
			if strings.HasPrefix(fix, "https://") {
				sub = append(sub, action("Fix: Open "+clip(strings.TrimPrefix(fix, "https://"), 50), func() { u.open(fix) }).withTip(fix))
			} else if fix != "" {
				sub = append(sub, action("Fix: Copy “"+clip(fix, 50)+"”", func() { u.copy(fix) }).withTip("Run it in a terminal; dcp tries again every few seconds"))
			}
		}
		if len(sub) > 0 {
			sub = append(sub, line())
		}
		name := p.Name
		switch {
		case p.Name == "tailscale" && p.On:
			sub = append(sub,
				choice("Anyone with the Link (Funnel)", !cfg.Private, func() { u.save(func(c *core.Config) { c.Private = false }) }),
				choice("My Tailnet Only (Serve)", cfg.Private, func() { u.save(func(c *core.Config) { c.Private = true }) }),
				line(),
				action("Turn Tailscale Sharing Off", func() { u.setProvider(name, false) }).withTip("Removes dcp's Funnel entry: the links stop working"),
			)
		case p.On:
			sub = append(sub,
				action("Sync Now", u.reload).withTip("dcp cloudflare sync: the tunnel, a DNS record per app, the connector, now"),
				line(),
				action("Turn Cloudflare Sharing Off", func() { u.setProvider(name, false) }).withTip("Stops the tunnel's connector; its DNS records stay"),
			)
		case p.Name == "cloudflare" && cfg.CloudflareZone == "":
			setup := "dcp cloudflare on --zone example.com --env-file .env"
			sub = append(sub, action("Set Up: Copy “"+setup+"”", func() { u.copy(setup) }).withTip("Run it in a terminal once: it checks the credentials, saves them and brings the tunnel up"))
		default:
			sub = append(sub, action("Turn "+title+" Sharing On", func() { u.setProvider(name, true) }))
		}
		if p.On && p.Online {
			sub = append(sub, action("Check Links…", u.checkLinks).withTip("dcp check: open every link from the outside: DNS, certificate, answer"))
		}
		if p.Name == "cloudflare" && !p.On && p.Zone != "" {
			sub = append(sub,
				action("Delete Tunnel and DNS Records…", u.purgeCloudflare).withTip("dcp cloudflare off --purge"),
				action("Forget Credentials…", u.forgetCloudflare).withTip("dcp cloudflare off --forget"),
			)
		}
		docs := p.Docs
		if docs == "" {
			docs = docsURL
		}
		sub = append(sub, action("Help: How "+title+" Sharing Works", func() { u.open(docs) }).withTip(docs))
		rows = append(rows, group(title+": "+label, sub...).withIcon(dot).withKey("provider:"+p.Name))
	}
	return rows
}

// problemRows put what needs a fix first: a provider that is on but not
// online, or local HTTPS not set up, each with the step that fixes it.
func (u *ui) problemRows(pv []core.Provider, local core.LocalState) []row {
	var rows []row
	for _, p := range pv {
		if !p.On || p.Online || p.Problem == "" {
			continue
		}
		title := map[string]string{"tailscale": "Tailscale", "cloudflare": "Cloudflare"}[p.Name]
		problem := title + ": " + p.Problem
		rows = append(rows, info(clip(problem, 70)).withIcon(dotRed).withTip(problem).withKey("problem:"+p.Name))
		if fix := p.Fix; strings.HasPrefix(fix, "https://") {
			rows = append(rows, action("Fix: Open "+clip(strings.TrimPrefix(fix, "https://"), 50), func() { u.open(fix) }).withTip(fix))
		} else if fix != "" {
			rows = append(rows, action("Fix: Copy “"+clip(fix, 50)+"”", func() { u.copy(fix) }).withTip("Run it in a terminal; dcp tries again by itself and picks it up"))
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return append(append([]row{heading("Needs attention")}, rows...), line())
}

// helpRows are the guides, each a click from the menu.
func (u *ui) helpRows() row {
	page := func(label, path string) row {
		url := "https://dev-code-proxy.com" + path
		return action(label, func() { u.open(url) }).withTip(url)
	}
	return group("Help",
		page("Desktop App Guide", "/desktop"),
		page("Local HTTPS Names", "/local-https"),
		page("Share Online: Tailscale and Cloudflare", "/share"),
		page("Webhooks and OAuth Callbacks", "/webhooks"),
		page("Commands", "/commands"),
		page("Troubleshooting", "/troubleshooting"),
		line(),
		action("Copy “dcp doctor”", func() { u.copy("dcp doctor") }).withTip("Checks everything in a terminal and prints the fix for each problem"),
	).withKey("help")
}

// ago is "12s ago", "4m ago".
func ago(t time.Time) string {
	d := time.Since(t)
	if d < time.Minute {
		return strconv.Itoa(int(d.Seconds())) + "s ago"
	}
	if d < time.Hour {
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	}
	return d.Round(time.Minute).String() + " ago"
}

func modeName(private bool) string {
	if private {
		return "your tailnet only"
	}
	return "anyone with the link"
}

// ownShareRows are the apps the app itself shares (no local HTTPS proxy here).
func (u *ui) ownShareRows(ts core.Provider, stats map[int]core.ProcessStats) []row {
	rows := []row{heading("Online")}
	if len(ts.Apps) == 0 {
		return append(rows, info("No dev servers shared yet"))
	}
	for _, s := range ts.Apps {
		var ps *core.ProcessStats
		if v, ok := stats[s.PID]; ok {
			ps = &v
		}
		v := appView{
			Name: s.Slug, Links: []namedLink{{"Tailscale", &core.Link{URL: s.URL, Public: s.Public, Shared: true}}},
			Address: "http://127.0.0.1:" + strconv.Itoa(s.Port), Facts: facts(s.Runtime, "", s.Port, s.PID), Stats: ps, Dir: s.Dir,
			Stop: strconv.Itoa(s.Port), PID: s.PID,
		}
		rows = append(rows, group(appLabel(s.Slug, s.Port, ps), u.appMenu(v)...).withKey("online:"+s.Slug+":"+strconv.Itoa(s.Port)))
	}
	return rows
}

// localRows are this machine's https://<name>.localhost apps.
func (u *ui) localRows(local core.LocalState, cfg core.Config) []row {
	title := "This Mac"
	if osName() != "macOS" {
		title = "This computer"
	}
	if n := len(local.Apps); n > 0 {
		title += " · " + plural(n, "app")
	}
	rows := []row{heading(title)}
	for _, a := range local.Apps {
		if a.Exited {
			rows = append(rows, info(a.Name+" (exited)").withTip(a.URL+" stopped; it leaves the list after a few scans").withKey("gone:"+a.Name))
			continue
		}
		v := appView{
			Name: a.Name, Local: a.URL, Links: []namedLink{{"Tailscale", a.Tailscale}, {"Cloudflare", a.Cloudflare}},
			Address: a.Local(), Facts: facts(a.Runtime, a.Source, a.Port, a.PID), Stats: a.Stats, Dir: a.Dir,
			Stop: a.Name, PID: a.PID,
		}
		key := "local:" + a.Name + ":" + strconv.Itoa(a.Port)
		for _, l := range v.Links {
			if l.Link != nil {
				key += ":" + l.Link.URL
			}
		}
		rows = append(rows, group(appLabel(a.Name+".localhost", a.Port, a.Stats), u.appMenu(v)...).withKey(key))
	}
	if !local.Proxy.Running {
		return append(rows,
			info("Local HTTPS is not set up").withIcon(dotRed),
			action("Copy Setup Command (dcp service install)", func() { u.copy("dcp service install") }),
		)
	}
	if len(local.Apps) == 0 {
		rows = append(rows, info("No apps yet: start a dev server"))
	}
	for _, n := range local.Notes {
		rows = append(rows, info(clip(n, 70)).withTip(n))
	}
	if cfg.LocalDashboard {
		rows = append(rows, action("Open Dashboard", func() { u.open("https://dcp.localhost") }).withTip("https://dcp.localhost: every app with its links, status per provider, requests and latency").withAccel("CmdOrCtrl+D"))
	}
	return append(rows,
		action("Rescan Now", u.reload).withTip("dcp reload: read the settings again and look for dev servers now").withAccel("CmdOrCtrl+R"),
		action("Restart Local Proxy", u.restart).withTip("dcp restart: a fresh copy takes over live, no sudo, no dropped requests"),
	)
}

// namedLink is one of an app's links online.
type namedLink struct {
	Provider string
	Link     *core.Link
}

// appView is one app as its submenu shows it.
type appView struct {
	Name    string
	Local   string      // https://<name>.localhost, "" when it has none
	Links   []namedLink // online, by provider (nil links are skipped)
	Address string      // http://127.0.0.1:<port>
	Facts   string
	Stats   *core.ProcessStats
	Dir     string
	Stop    string // what core.PlanStop gets: a name or a port
	PID     int
}

// appMenu is an app's submenu: its links to open, what to copy, and its
// process, each line readable and a click away (a process line copies itself).
func (u *ui) appMenu(v appView) []row {
	rows := []row{heading("Open")}
	if v.Local != "" {
		rows = append(rows, action(v.Local, func() { u.open(v.Local) }).withTip("This computer"))
	}
	for _, l := range v.Links {
		if l.Link == nil {
			continue
		}
		link, label, tip, open := l.Link.URL, l.Link.URL, l.Provider+": "+onlineScope(l.Link.Public), func() {}
		open = func() { u.open(link) }
		if !l.Link.Shared {
			label += "   (not online)"
			tip += ". It opens nothing until " + l.Provider + " sharing is online"
			provider := strings.ToLower(l.Provider)
			open = func() { u.offerSharing(provider, link) }
		}
		rows = append(rows, action(label, open).withTip(tip))
	}
	rows = append(rows, action(v.Address, func() { u.open(v.Address) }).withTip("The app itself, without dcp"))

	rows = append(rows, heading("Copy"))
	details := []string{v.Name, "URL: " + v.Local}
	if v.Local != "" {
		rows = append(rows, action("Local URL", func() { u.copy(v.Local) }))
	}
	for _, l := range v.Links {
		if l.Link == nil {
			continue
		}
		link := l.Link.URL
		rows = append(rows, action(l.Provider+" Link", func() { u.copy(link) }).withTip(link))
		details = append(details, l.Provider+": "+link)
	}
	details = append(details, "Address: "+v.Address, v.Facts, statsText(v.Stats), "Folder: "+v.Dir)
	rows = append(rows, action("All Details", func() { u.copy(joinLines(details)) }))

	rows = append(rows, heading("Process"))
	copyLine := func(text string) row { return action(text, func() { u.copy(text) }).withTip("Click to copy") }
	rows = append(rows, copyLine(v.Facts))
	if v.Stats != nil {
		rows = append(rows, copyLine(statsText(v.Stats)))
	}
	if v.Dir != "" {
		rows = append(rows, action(homeShort(v.Dir), func() { u.reveal(v.Dir) }).withTip(folderLabel()))
	}
	return append(rows, line(), action("Stop…", func() { u.confirmStop(v.Stop) }).disabled(v.PID == 0))
}

func onlineScope(public bool) string {
	if public {
		return "Anyone with the link (Tailscale Funnel)"
	}
	return "Your tailnet only (Tailscale Serve)"
}

// appLabel is an app's row: its name and port, with CPU and memory when known.
func appLabel(name string, port int, ps *core.ProcessStats) string {
	label := name + "  :" + strconv.Itoa(port)
	if ps == nil {
		return label
	}
	return label + "    " + ps.CPUText() + " · " + ps.MemoryText()
}

// facts is "node · found · port 3000 · pid 4821".
func facts(rt, source string, port, pid int) string {
	var parts []string
	if rt != "" {
		parts = append(parts, rt)
	}
	switch source {
	case "run":
		parts = append(parts, "dcp run")
	case "found":
		parts = append(parts, "found")
	}
	parts = append(parts, "port "+strconv.Itoa(port))
	if pid > 0 {
		parts = append(parts, "pid "+strconv.Itoa(pid))
	}
	return strings.Join(parts, " · ")
}

// statsText is "3.2% CPU · 182 MB · 4 processes · up 2h13m".
func statsText(ps *core.ProcessStats) string {
	if ps == nil {
		return ""
	}
	return ps.CPUText() + " CPU · " + ps.MemoryText() + " · " + plural(ps.Procs, "process") + " · up " + ps.UpText()
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	if strings.HasSuffix(what, "s") {
		return strconv.Itoa(n) + " " + what + "es"
	}
	return strconv.Itoa(n) + " " + what + "s"
}

func joinLines(lines []string) string {
	var out []string
	for _, l := range lines {
		if l != "" && !strings.HasSuffix(l, ": ") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// homeShort is dir with the home folder as ~.
func homeShort(dir string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(dir, home) {
		return "~" + strings.TrimPrefix(dir, home)
	}
	return dir
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func osName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	}
	return "Linux"
}
