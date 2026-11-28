package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/meabed/tailscale-proxy/core"
)

// rows is the whole tray menu: sharing online, its apps, this machine's
// https://*.localhost apps, settings, and the app itself.
func (u *ui) rows(sv shareView) []row {
	u.mu.Lock()
	cfg, health, update, local, online, busy := u.cfg, u.health, u.update, u.local, u.online, u.busy
	u.mu.Unlock()

	rows := u.sharingRows(sv, cfg, health, busy)
	rows = append(rows, line())
	rows = append(rows, u.onlineRows(sv, cfg, online, local)...)
	rows = append(rows, line())
	rows = append(rows, u.localRows(local, cfg)...)
	rows = append(rows, line(), u.settingsRows(cfg))
	if update.Newer {
		rows = append(rows, action("Update Available: "+update.Latest+"…", u.showUpdate).withIcon(dotAmber))
	} else {
		rows = append(rows, action("Check for Updates…", u.checkUpdate))
	}
	rows = append(rows,
		action("Documentation", func() { u.open(docsURL) }),
		action("About "+appName, u.about),
		line(),
		action("Quit "+appName, u.quit).withAccel("CmdOrCtrl+Q"),
	)
	return rows
}

// sharingRows: is it online, as what, what to fix, and the switch.
func (u *ui) sharingRows(sv shareView, cfg core.Config, health core.TailscaleHealth, busy string) []row {
	var rows []row
	switch {
	case !health.Installed && health.Detail != "":
		rows = append(rows,
			info("Tailscale is not installed").withIcon(dotRed),
			action("Get Tailscale…", func() { u.open("https://tailscale.com/download") }),
		)
	case busy != "":
		rows = append(rows, info(busy).withIcon(dotAmber))
	case !sv.On:
		rows = append(rows, info("Sharing online is off").withIcon(dotGray))
	case sv.Problem != "":
		rows = append(rows, info("Not online: "+clip(sv.Problem, 60)).withIcon(dotRed).withTip(sv.Problem))
		fix := sv.Fix
		if strings.HasPrefix(fix, "https://") {
			rows = append(rows, action("Fix: Open "+clip(strings.TrimPrefix(fix, "https://"), 50), func() { u.open(fix) }).withTip(fix))
		} else if fix != "" {
			rows = append(rows, action("Fix: Copy “"+clip(fix, 50)+"”", func() { u.copy(fix) }).withTip("Run it in a terminal; tsp tries again every few seconds"))
		}
	case sv.Live:
		rows = append(rows, info("Sharing online: "+modeName(!sv.Public)).withIcon(dotGreen))
	default:
		rows = append(rows, info("Sharing online starts…").withIcon(dotAmber))
	}
	if sv.Live && sv.Base != "" {
		base := sv.Base
		rows = append(rows, action(strings.TrimPrefix(base, "https://"), func() { u.copy(base) }).withTip("Copy "+base))
	}
	label, tip := "Turn Sharing On", "Every dev server gets its Tailscale link, after reboots too"
	if sv.On {
		label, tip = "Turn Sharing Off", "Removes tsp's Tailscale entry; the links stop working"
	}
	return append(rows,
		action(label, func() { u.setShare(!sv.On) }).withTip(tip).disabled(busy != ""),
		group("Share With",
			choice("Anyone with the link (Funnel)", !cfg.Private, func() { u.save(func(c *core.Config) { c.Private = false }) }),
			choice("My tailnet only (Serve)", cfg.Private, func() { u.save(func(c *core.Config) { c.Private = true }) }),
		),
	)
}

func modeName(private bool) string {
	if private {
		return "your tailnet only"
	}
	return "anyone with the link"
}

// onlineRows are the apps shared online, one submenu each.
func (u *ui) onlineRows(sv shareView, cfg core.Config, stats map[int]core.ProcessStats, local core.LocalState) []row {
	names := map[int]string{} // the same dev server's https://<name>.localhost, by port
	for _, a := range local.Apps {
		if !a.Exited {
			names[a.Port] = a.URL
		}
	}
	title := "Online"
	if sv.Live && len(sv.Apps) > 0 {
		title += " · " + plural(len(sv.Apps), "app")
	}
	rows := []row{heading(title)}
	switch {
	case !sv.On:
		return append(rows, info("Turn Sharing On to give each dev server its link"))
	case !sv.Live:
		return append(rows, info("Each app's link opens once sharing is online"))
	case len(sv.Apps) == 0:
		return append(rows, info("No dev servers on ports "+cfg.Ports+" yet"))
	}
	for _, s := range sv.Apps {
		var ps *core.ProcessStats
		if v, ok := stats[s.PID]; ok {
			ps = &v
		}
		v := appView{
			Name: s.Slug, Local: names[s.Port], Online: s.URL, OnlineShared: true, OnlinePublic: s.Public,
			Address: "http://127.0.0.1:" + strconv.Itoa(s.Port), Facts: facts(s.Runtime, "", s.Port, s.PID), Stats: ps, Dir: s.Dir,
			Stop: strconv.Itoa(s.Port), PID: s.PID,
		}
		rows = append(rows, group(appLabel(s.Slug, s.Port, ps), u.appMenu(v)...).withKey("online:"+s.Slug+":"+strconv.Itoa(s.Port)+":"+v.Local))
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
			Name: a.Name, Local: a.URL, Online: a.Online, OnlineShared: a.Shared, OnlinePublic: a.Public,
			Address: a.Local(), Facts: facts(a.Runtime, a.Source, a.Port, a.PID), Stats: a.Stats, Dir: a.Dir,
			Stop: a.Name, PID: a.PID,
		}
		rows = append(rows, group(appLabel(a.Name+".localhost", a.Port, a.Stats), u.appMenu(v)...).withKey("local:"+a.Name+":"+strconv.Itoa(a.Port)+":"+a.Online))
	}
	if !local.Proxy.Running {
		return append(rows,
			info("Local HTTPS is not set up").withIcon(dotRed),
			action("Copy Setup Command (tsp service install)", func() { u.copy("tsp service install") }),
		)
	}
	if len(local.Apps) == 0 {
		rows = append(rows, info("No apps yet: start a dev server"))
	}
	for _, n := range local.Notes {
		rows = append(rows, info(clip(n, 70)).withTip(n))
	}
	if cfg.LocalDashboard {
		rows = append(rows, action("Open Dashboard", func() { u.open("https://tsp.localhost") }).withTip("https://tsp.localhost: requests, latency and logs"))
	}
	return append(rows,
		action("Rescan Now", u.reload).withTip("tsp reload: read the settings again and look for dev servers now"),
		action("Restart Local Proxy", u.restart).withTip("tsp restart: a fresh copy takes over live, no sudo, no dropped requests"),
	)
}

// appView is one app as its submenu shows it.
type appView struct {
	Name                       string
	Local                      string // https://<name>.localhost, "" when it has none
	Online                     string // its Tailscale link, "" when it has none
	OnlineShared, OnlinePublic bool
	Address                    string // http://127.0.0.1:<port>
	Facts                      string
	Stats                      *core.ProcessStats
	Dir                        string
	Stop                       string // what core.PlanStop gets: a name or a port
	PID                        int
}

// appMenu is an app's submenu: its links to open, what to copy, and its
// process, each line readable and a click away (a process line copies itself).
func (u *ui) appMenu(v appView) []row {
	rows := []row{heading("Open")}
	if v.Local != "" {
		rows = append(rows, action(v.Local, func() { u.open(v.Local) }).withTip("This computer"))
	}
	if v.Online != "" {
		label, tip, open := v.Online, onlineScope(v.OnlinePublic), func() { u.open(v.Online) }
		if !v.OnlineShared {
			label += "   (not shared)"
			tip += ". It opens nothing until sharing is on"
			open = func() { u.offerSharing(v.Online) }
		}
		rows = append(rows, action(label, open).withTip(tip))
	}
	rows = append(rows, action(v.Address, func() { u.open(v.Address) }).withTip("The app itself, without tsp"))

	rows = append(rows, heading("Copy"))
	if v.Local != "" {
		rows = append(rows, action("Local URL", func() { u.copy(v.Local) }))
	}
	if v.Online != "" {
		rows = append(rows, action("Tailscale Link", func() { u.copy(v.Online) }).withTip(v.Online))
	}
	details := []string{v.Name, "URL: " + v.Local, "Tailscale: " + v.Online, "Address: " + v.Address, v.Facts, statsText(v.Stats), "Folder: " + v.Dir}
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
		parts = append(parts, "tsp run")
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
