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
func (u *ui) rows(st core.Status) []row {
	u.mu.Lock()
	cfg, health, update, local, online, busy := u.cfg, u.health, u.update, u.local, u.online, u.busy
	u.mu.Unlock()

	rows := u.sharingRows(st, cfg, health, busy)
	rows = append(rows, line())
	rows = append(rows, u.onlineRows(st, cfg, online, local)...)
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

// sharingRows: is it sharing online, as what, and the switch.
func (u *ui) sharingRows(st core.Status, cfg core.Config, health core.TailscaleHealth, busy string) []row {
	var rows []row
	switch {
	case !health.Installed && health.Detail != "":
		rows = append(rows,
			info("Tailscale is not installed").withIcon(dotRed),
			action("Get Tailscale…", func() { u.open("https://tailscale.com/download") }),
		)
	case health.Installed && !health.Up:
		rows = append(rows,
			info("Tailscale is not signed in").withIcon(dotRed),
			action("Copy Sign-in Command (tailscale up)", func() { u.copy("tailscale up") }),
		)
	case busy != "":
		rows = append(rows, info(busy).withIcon(dotAmber))
	case st.Running:
		rows = append(rows, info("Sharing online: "+modeName(cfg.Private)).withIcon(dotGreen))
	case st.Err != "":
		rows = append(rows, info("Not sharing: it stopped with an error").withIcon(dotRed))
	default:
		rows = append(rows, info("Not sharing online").withIcon(dotGray))
	}
	if st.Running && st.PublicBase != "" {
		base := st.PublicBase
		rows = append(rows, action(strings.TrimPrefix(base, "https://"), func() { u.copy(base) }).withTip("Copy "+base))
	}
	if st.Err != "" {
		rows = append(rows, info(clip(st.Err, 70)).withTip(st.Err))
	}
	label := "Start Sharing"
	if st.Running {
		label = "Stop Sharing"
	}
	rows = append(rows,
		action(label, u.toggleSharing).disabled(busy != ""),
		group("Share With",
			choice("Anyone with the link (Funnel)", !cfg.Private, func() { u.save(func(c *core.Config) { c.Private = false }) }),
			choice("My tailnet only (Serve)", cfg.Private, func() { u.save(func(c *core.Config) { c.Private = true }) }),
		),
	)
	return rows
}

func modeName(private bool) string {
	if private {
		return "your tailnet only"
	}
	return "public link"
}

// onlineRows are the apps shared online, one submenu each.
func (u *ui) onlineRows(st core.Status, cfg core.Config, stats map[int]core.ProcessStats, local core.LocalState) []row {
	names := map[int]string{} // the same dev server's https://<name>.localhost, by port
	for _, a := range local.Apps {
		if !a.Exited {
			names[a.Port] = a.URL
		}
	}
	title := "Online"
	if len(st.Services) > 0 {
		title += " · " + plural(len(st.Services), "app")
	}
	rows := []row{heading(title)}
	if len(st.Services) == 0 {
		msg := "Start Sharing to put your dev servers online"
		if st.Running {
			msg = "No dev servers on ports " + cfg.Ports + " yet"
		}
		return append(rows, info(msg))
	}
	for _, s := range st.Services {
		var ps *core.ProcessStats
		if v, ok := stats[s.PID]; ok {
			ps = &v
		}
		local := "http://127.0.0.1:" + strconv.Itoa(s.Port)
		name := names[s.Port]
		details := []string{s.Slug, "Online: " + s.URL, "URL: " + name, "Local: " + local, facts(s.Runtime, "", s.Port, s.PID), statsText(ps), "Folder: " + s.Dir}
		sub := []row{
			action("Open "+s.URL, func() { u.open(s.URL) }),
			action("Copy Link", func() { u.copy(s.URL) }),
		}
		if name != "" {
			sub = append(sub, action("Open "+name, func() { u.open(name) }))
		}
		sub = append(sub,
			action("Open "+local, func() { u.open(local) }),
			line(),
			info(facts(s.Runtime, "", s.Port, s.PID)),
		)
		if ps != nil {
			sub = append(sub, info(statsText(ps)))
		}
		if s.Dir != "" {
			dir := s.Dir
			sub = append(sub, action(folderLabel()+": "+homeShort(dir), func() { u.reveal(dir) }))
		}
		sub = append(sub,
			action("Copy Details", func() { u.copy(joinLines(details)) }),
			line(),
			action("Stop…", func() { u.confirmStop(strconv.Itoa(s.Port)) }).disabled(s.PID == 0),
		)
		rows = append(rows, group(appLabel(s.Slug, ps), sub...).withKey("online:"+s.Slug+":"+strconv.Itoa(s.Port)+":"+name))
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
		details := []string{a.Name, "URL: " + a.URL, "Online: " + a.Online, "Local: " + a.Local(), facts(a.Runtime, a.Source, a.Port, a.PID), statsText(a.Stats), "Folder: " + a.Dir}
		sub := []row{
			action("Open "+a.URL, func() { u.open(a.URL) }),
			action("Copy URL", func() { u.copy(a.URL) }),
		}
		if a.Online != "" {
			scope := "your tailnet only"
			if a.Public {
				scope = "anyone with the link"
			}
			online := a.Online
			sub = append(sub,
				action("Open "+online, func() { u.open(online) }).withTip("Online: "+scope),
				action("Copy Online Link", func() { u.copy(online) }).withTip("Online: "+scope),
			)
		}
		sub = append(sub,
			action("Open "+a.Local(), func() { u.open(a.Local()) }),
			line(),
		)
		sub = append(sub,
			info(facts(a.Runtime, a.Source, a.Port, a.PID)),
		)
		if a.Stats != nil {
			sub = append(sub, info(statsText(a.Stats)))
		}
		if a.Dir != "" {
			dir := a.Dir
			sub = append(sub, action(folderLabel()+": "+homeShort(dir), func() { u.reveal(dir) }))
		}
		sub = append(sub,
			action("Copy Details", func() { u.copy(joinLines(details)) }),
			line(),
			action("Stop…", func() { u.confirmStop(a.Name) }),
		)
		rows = append(rows, group(appLabel(a.Name+".localhost", a.Stats), sub...).withKey("local:"+a.Name+":"+strconv.Itoa(a.Port)+":"+a.Online))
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
	return rows
}

// appLabel is an app's row: its name, with CPU and memory when known.
func appLabel(name string, ps *core.ProcessStats) string {
	if ps == nil {
		return name
	}
	return name + "    " + ps.CPUText() + " · " + ps.MemoryText()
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
