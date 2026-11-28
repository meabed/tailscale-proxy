package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/meabed/tailscale-proxy/core"
)

// settingsRows is the Settings submenu: every setting of ~/.tsp/config.json
// (the CLI's `tsp configure`), grouped by what it changes. Values with many
// possibilities offer the common ones, plus the current one when it is not.

var (
	portPresets     = []string{"3000-6000", "3000-9999", "1024-65535"}
	intervalPresets = []int{5, 10, 20, 30, 60}
	dropPresets     = []int{1, 3, 5, 10}
	httpsPorts      = []int{443, 8443, 10000}
)

func (u *ui) settingsRows(cfg core.Config) row {
	set := func(change func(*core.Config)) func() { return func() { u.save(change) } }
	flag := func(label string, on bool, change func(*core.Config, bool)) row {
		return toggle(label, on, func(v bool) { u.save(func(c *core.Config) { change(c, v) }) })
	}

	ports := []row{}
	for _, p := range withCurrent(portPresets, cfg.Ports) {
		ports = append(ports, choice(strings.Replace(p, "-", "–", 1), p == cfg.Ports, set(func(c *core.Config) { c.Ports = p })))
	}
	ports = append(ports, line(), action("Other Range: Edit Config File…", u.openConfig))

	interval := []row{}
	for _, s := range withCurrent(intervalPresets, cfg.Interval) {
		interval = append(interval, choice(strconv.Itoa(s)+" seconds", s == cfg.Interval, set(func(c *core.Config) { c.Interval = s })))
	}
	drop := []row{}
	for _, n := range withCurrent(dropPresets, cfg.DeregisterCycles) {
		drop = append(drop, choice("After "+plural(n, "missed scan"), n == cfg.DeregisterCycles, set(func(c *core.Config) { c.DeregisterCycles = n })))
	}
	https := []row{}
	for _, p := range withCurrent(httpsPorts, cfg.HTTPSPort) {
		https = append(https, choice(strconv.Itoa(p), p == cfg.HTTPSPort, set(func(c *core.Config) { c.HTTPSPort = p })))
	}

	return group("Settings",
		heading("Finding dev servers"),
		group("Ports: "+strings.Replace(cfg.Ports, "-", "–", 1), ports...),
		group("Runtimes: "+runtimesLabel(cfg.Runtimes), u.runtimeRows(cfg)...),
		flag("Every Listening Process, Not Only Web Servers", cfg.All, func(c *core.Config, v bool) { c.All = v }),
		flag("Docker Containers", cfg.Docker, func(c *core.Config, v bool) { c.Docker = v }),
		group("Scan Every "+strconv.Itoa(cfg.Interval)+"s", interval...),
		group("Drop a Stopped App", drop...),

		heading("Sharing online"),
		group("HTTPS Port: "+strconv.Itoa(cfg.HTTPSPort), https...),
		flag("Send the Public Host to Apps (X-Forwarded-Host)", cfg.ForwardHost, func(c *core.Config, v bool) { c.ForwardHost = v }),
		flag("Treat - and _ Alike in Paths", cfg.MatchSeparators, func(c *core.Config, v bool) { c.MatchSeparators = v }),
		flag("Log Requests", cfg.LogRequests, func(c *core.Config, v bool) { c.LogRequests = v }),
		group("MagicDNS When Sharing Starts",
			choice("Leave As It Is", cfg.AcceptDNS == "", set(func(c *core.Config) { c.AcceptDNS = "" })),
			choice("Turn On", cfg.AcceptDNS == "true", set(func(c *core.Config) { c.AcceptDNS = "true" })),
			choice("Turn Off", cfg.AcceptDNS == "false", set(func(c *core.Config) { c.AcceptDNS = "false" })),
		),

		heading("https://*.localhost"),
		flag("Name Every Dev Server Found", cfg.Discover, func(c *core.Config, v bool) { c.Discover = v }).withTip("Off: only apps started with tsp run get a name"),
		flag("Dashboard at tsp.localhost", cfg.LocalDashboard, func(c *core.Config, v bool) { c.LocalDashboard = v }),
		flag("Answer Names Nothing Serves", cfg.LocalCatchAll, func(c *core.Config, v bool) { c.LocalCatchAll = v }).withTip("On: a page that lists what runs. Off: no answer, as if nothing listened"),
		group("Request Log",
			choice("Errors and Slow Requests", cfg.LocalRequestLog == "errors", set(func(c *core.Config) { c.LocalRequestLog = "errors" })),
			choice("Every Request", cfg.LocalRequestLog == "all", set(func(c *core.Config) { c.LocalRequestLog = "all" })),
			choice("Off", cfg.LocalRequestLog == "off", set(func(c *core.Config) { c.LocalRequestLog = "off" })),
		),
		flag("Install Updates Automatically", cfg.AutoUpdate, func(c *core.Config, v bool) { c.AutoUpdate = v }),

		heading("App"),
		toggle("Open at Login", autostartEnabled(), u.setAutostart),
		toggle("Start Sharing When the App Opens", loadPrefs().ShareAtLaunch, func(on bool) {
			if err := savePrefs(prefs{ShareAtLaunch: on}); err != nil {
				u.fail("Could not save the setting", err.Error())
			}
			u.refreshSoon()
		}),
		line(),
		action("Edit Config File…", u.openConfig),
	)
}

// runtimeRows: all runtimes, or the ones ticked.
func (u *ui) runtimeRows(cfg core.Config) []row {
	known := core.KnownRuntimes()
	picked := splitCSV(cfg.Runtimes)
	rows := []row{toggle("All Runtimes", len(picked) == 0, func(on bool) {
		if on {
			u.save(func(c *core.Config) { c.Runtimes = "" })
		}
	}), line()}
	for _, rt := range known {
		on := len(picked) == 0 || slices.Contains(picked, rt)
		rows = append(rows, toggle(rt, on, func(v bool) {
			next := picked
			if len(next) == 0 {
				next = slices.Clone(known)
			}
			next = slices.DeleteFunc(next, func(s string) bool { return s == rt })
			if v {
				next = append(next, rt)
			}
			if len(next) == 0 || len(next) == len(known) {
				next = nil // none or every one ticked: all runtimes
			}
			slices.Sort(next)
			u.save(func(c *core.Config) { c.Runtimes = strings.Join(next, ",") })
		}))
	}
	return rows
}

func runtimesLabel(csv string) string {
	if picked := splitCSV(csv); len(picked) > 0 {
		return clip(strings.Join(picked, ", "), 30)
	}
	return "All"
}

func splitCSV(csv string) []string {
	var out []string
	for _, s := range strings.Split(csv, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// withCurrent is presets with the current value added when it is not one.
func withCurrent[T comparable](presets []T, current T) []T {
	var zero T
	if current == zero || slices.Contains(presets, current) {
		return presets
	}
	return append(slices.Clone(presets), current)
}

func (u *ui) openConfig() {
	path, err := core.ConfigPath()
	if err == nil {
		_, err = core.SaveConfig(u.currentConfig()) // the file exists, with every key, before an editor opens it
	}
	if err != nil {
		u.fail("Could not open the config file", err.Error())
		return
	}
	u.reveal(path)
}

func (u *ui) currentConfig() core.Config {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cfg
}

func (u *ui) setAutostart(on bool) {
	err := disableAutostart()
	if on {
		err = enableAutostart()
	}
	if err != nil {
		u.fail("Could not change Open at Login", err.Error())
	}
	u.refreshSoon()
}
