package core

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"time"
)

func cmdConfigure(argv []string) int {
	cfg, _, _, _ := LoadConfig()
	fs := flag.NewFlagSet("configure", flag.ContinueOnError)
	fs.StringVar(&cfg.Ports, "ports", cfg.Ports, "port range or single port to scan")
	fs.BoolVar(&cfg.All, "all", cfg.All, "include all listeners")
	fs.StringVar(&cfg.Runtimes, "runtimes", cfg.Runtimes, "comma-separated runtimes")
	fs.BoolVar(&cfg.Share, "share", cfg.Share, "the local HTTPS proxy shares every dev server online, after reboots too (default on; --share=false: off)")
	fs.BoolVar(&cfg.Private, "private", cfg.Private, "share privately via Serve (your tailnet only) instead of Funnel")
	fs.StringVar(&cfg.Bind, "bind", cfg.Bind, "proxy listen address")
	fs.IntVar(&cfg.Port, "port", cfg.Port, "local proxy HTTP port")
	fs.IntVar(&cfg.Interval, "interval", cfg.Interval, "re-scan period (seconds)")
	fs.IntVar(&cfg.HTTPSPort, "https-port", cfg.HTTPSPort, "public/tailnet HTTPS port")
	fs.IntVar(&cfg.DeregisterCycles, "deregister-cycles", cfg.DeregisterCycles, "missing scans before removal")
	fs.BoolVar(&cfg.LogRequests, "log-requests", cfg.LogRequests, "log each proxied request")
	fs.BoolVar(&cfg.ForwardHost, "forward-host", cfg.ForwardHost, "forward the public host to apps")
	fs.BoolVar(&cfg.MatchSeparators, "match-separators", cfg.MatchSeparators, "match slugs with '-' and '_' interchangeably")
	fs.BoolVar(&cfg.Docker, "docker", cfg.Docker, "also query Docker API for containers")
	fs.StringVar(&cfg.AcceptDNS, "accept-dns", cfg.AcceptDNS, "set Tailscale MagicDNS (true|false) on start; empty = leave it alone")
	fs.BoolVar(&cfg.AutoUpdate, "auto-update", cfg.AutoUpdate, "the local HTTPS proxy installs new releases itself (--auto-update=false to stop)")
	fs.BoolVar(&cfg.Discover, "discover", cfg.Discover, "the local HTTPS proxy serves every dev server it finds at https://<name>.localhost (--discover=false: only tsp run apps)")
	fs.BoolVar(&cfg.LocalDashboard, "dashboard", cfg.LocalDashboard, "the local HTTPS proxy serves its dashboard at https://tsp.localhost (--dashboard=false: no dashboard)")
	fs.BoolVar(&cfg.LocalCatchAll, "catch-all", cfg.LocalCatchAll, "the local HTTPS proxy answers every .localhost name: one nothing serves gets a page listing what runs (default off: no answer)")
	fs.StringVar(&cfg.LocalRequestLog, "local-request-log", cfg.LocalRequestLog, "the local HTTPS proxy's request log: errors (failed, 5xx, slow), all, off")
	if err := fs.Parse(argv); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if _, err := parsePortRange(cfg.Ports); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if !slices.Contains([]string{"errors", "all", "off"}, cfg.LocalRequestLog) {
		fmt.Fprintf(os.Stderr, "invalid --local-request-log %q: use errors, all or off\n", cfg.LocalRequestLog)
		return 2
	}
	if !validAcceptDNS(cfg.AcceptDNS) {
		fmt.Fprintf(os.Stderr, "invalid --accept-dns %q: use true or false\n", cfg.AcceptDNS)
		return 2
	}
	path, err := SaveConfig(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not save config:", err)
		return 1
	}
	out, _ := json.MarshalIndent(cfg, "", "  ")
	fmt.Printf("Saved %s:\n%s\n\nRun `tsp` to start with this config.\n", path, out)
	return 0
}

func cmdReset(argv []string) int {
	cfg, _, _, _ := LoadConfig()
	fs := flag.NewFlagSet("reset", flag.ContinueOnError)
	private := fs.Bool("private", cfg.Private, "reset the Serve entry instead of Funnel")
	if code, stop := parseFlags(fs, argv); stop {
		return code
	}
	mode := modeOf(*private)
	if dir, err := stateDir(); err == nil {
		if _, ok := proxyShare(dir, 0); ok {
			fmt.Fprintln(os.Stderr, "tsp reset: the local HTTPS proxy shares online and would put the entry back: tsp configure --share=false turns sharing off and removes it")
			return 1
		}
	}
	if err := exposeReset(execRunner{}, mode); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("%s reset.\n", mode.label())
	return 0
}

func cmdStatus(argv []string) int {
	mode, dcfg, httpsPort, exit := queryConfig(argv)
	if exit >= 0 {
		return exit
	}
	if out, err := exposeStatus(execRunner{}, mode); err != nil {
		fmt.Fprintln(os.Stderr, "status:", err)
	} else {
		fmt.Printf("%s status:\n%s\n", mode.label(), out)
	}
	code := printDiscovered(dcfg, mode, httpsPort)
	if dir, err := stateDir(); err == nil {
		if rows := summarize(readHistory(dir, time.Now().Add(-time.Hour)), "start"); len(rows) > 0 {
			printSummaries("Requests per project, last hour (tsp stats --since 24h for more)", rows)
		}
	}
	return code
}

func cmdList(argv []string) int {
	mode, dcfg, httpsPort, exit := queryConfig(argv)
	if exit >= 0 {
		return exit
	}
	return printDiscovered(dcfg, mode, httpsPort)
}

// shareCheck is sharing online as the local HTTPS proxy runs it.
func shareCheck() check {
	cfg, _, _, _ := LoadConfig()
	dir, err := stateDir()
	switch {
	case err != nil:
		return check{Name: "sharing online", Detail: err.Error()}
	case !cfg.Share:
		return check{Name: "sharing online is off", OK: true, Note: "tsp configure --share turns it on: every dev server gets a Tailscale link, after reboots too"}
	}
	px, running := runningProxy(dir)
	st, ok := proxyShare(dir, 0)
	switch {
	case !running:
		return check{Name: "sharing online: the local HTTPS proxy runs it, and it is not running", Fix: "tsp service install"}
	case !ok:
		return check{Name: "sharing online: the proxy (tsp " + px.Version + ") has not shared yet", OK: true, Note: "a tsp before 1.22 does not share: it moves to this one by itself within a minute"}
	case st.Problem != "":
		return check{Name: "sharing online: " + st.Problem, Fix: st.Fix}
	}
	scope := "Funnel, anyone with a link"
	if st.Mode == "serve" {
		scope = "Serve, your tailnet only"
	}
	return check{Name: fmt.Sprintf("sharing online (%s) at %s/: %s", scope, st.Base, plural(len(st.Apps), "app")), OK: true}
}

func cmdDoctor(argv []string) int {
	mode, dcfg, _, exit := queryConfig(argv)
	if exit >= 0 {
		return exit
	}
	fmt.Println("Sharing online (https://<machine>.<tailnet>.ts.net/<project>/, through Tailscale)")
	exposeOK := printChecks(append(runDoctor(execRunner{}, newDiscoverer(execRunner{}), dcfg, mode), shareCheck()))
	fmt.Println("\nLocal HTTPS names (https://<name>.localhost: every dev server found, and tsp run apps)")
	s, supported := servicePlatform()
	checks, err := localHTTPSChecks(s, supported)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	localOK := printChecks(checks)
	fmt.Println()
	switch {
	case exposeOK && localOK:
		fmt.Println("All checks passed: your dev servers answer at https://<name>.localhost and online at their Tailscale links.")
		if note := boardNote("Every app with both links: %s"); note != "" {
			fmt.Println(note)
		}
		return 0
	case exposeOK:
		fmt.Println("Sharing online is ready. Local HTTPS names need the fixes above (usually one `tsp service install`).")
	case localOK:
		fmt.Println("Local HTTPS names work" + boardNote(" (%s)") + ". Sharing online needs the Tailscale fixes above.")
	default:
		fmt.Println("Fix the items marked ✗ (each shows its command), then run `tsp doctor` again.")
	}
	return 1
}

// parseFlags parses argv into fs; stop=true means exit now with code (0 after
// -h/--help, 2 after a bad flag, whose error the flag package already printed).
func parseFlags(fs *flag.FlagSet, argv []string) (code int, stop bool) {
	err := fs.Parse(argv)
	if err == nil {
		return 0, false
	}
	if err == flag.ErrHelp {
		return 0, true
	}
	return 2, true
}

// queryConfig parses the shared discovery/mode flags (seeded from saved config)
// for list/status/doctor. exit >= 0: stop with that code (help, a bad flag or
// a bad --ports, which is printed).
func queryConfig(argv []string) (mode Mode, dcfg discoverConfig, httpsPort, exit int) {
	cfg, _, _, _ := LoadConfig()
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	portsRaw := fs.String("ports", cfg.Ports, "port range or single port")
	all := fs.Bool("all", cfg.All, "include all listeners")
	runtimesRaw := fs.String("runtimes", cfg.Runtimes, "comma-separated runtimes")
	private := fs.Bool("private", cfg.Private, "private (Serve) mode")
	port := fs.Int("https-port", cfg.HTTPSPort, "public/tailnet HTTPS port")
	docker := fs.Bool("docker", cfg.Docker, "also query Docker API for containers")
	if code, stop := parseFlags(fs, argv); stop {
		return 0, discoverConfig{}, 0, code
	}
	rng, err := parsePortRange(*portsRaw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 0, discoverConfig{}, 0, 2
	}
	return modeOf(*private), discoverConfig{rng: rng, all: *all, runtimes: parseRuntimes(*runtimesRaw), docker: *docker}, *port, -1
}

// cmdRoutes lists the names served at https://<name>.localhost: tsp run's (from
// the route files) and the ones the proxy found (from its admin socket).
func cmdRoutes(argv []string) int {
	fs := flag.NewFlagSet("routes", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(argv); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, routes, notes := currentRoutes(dir)
	links, _, sharing := appLinks(dir, routes)
	if *asJSON {
		type routeJSON struct {
			localRoute
			Online *onlineLink `json:"online,omitempty"` // its Tailscale link, while tsp shares it
		}
		out := []routeJSON{}
		for _, rt := range routes {
			r := routeJSON{localRoute: rt}
			if l, ok := links[rt.Port]; ok {
				r.Online = &l
			}
			out = append(out, r)
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if len(routes) == 0 {
		fmt.Println("No apps are running. Start a dev server as usual: tsp finds it and serves it at https://<folder>.localhost")
		fmt.Println("(name it with .tsp.json { \"name\": \"api.acme\" }), or run one through tsp: tsp run <name> -- '<command>'.")
	} else {
		fmt.Printf("%-44s %-6s %-6s %s\n", "NAME", "FROM", "PORT", "FOLDER")
		for _, rt := range routes {
			folder := homeShort(rt.Dir)
			if rt.Runtime != "" {
				folder += " (" + rt.Runtime + ")"
			}
			fmt.Printf("%-44s %-6s %-6d %s\n", rt.URL(), rt.Source, rt.Port, folder)
			if l, ok := links[rt.Port]; ok {
				scope := "tailnet only"
				if l.Public {
					scope = "public link"
				}
				if !l.Shared {
					scope += ", once you run tsp"
				}
				fmt.Printf("  online: %s (%s)\n", l.URL, scope)
			}
		}
		if !sharing {
			fmt.Println("Not shared online: tsp (or tsp --private) gives each app a Tailscale link.")
		}
	}
	for _, n := range notes {
		fmt.Println("note: " + n)
	}
	if note := boardNote("Live, with requests per name: %s"); note != "" {
		fmt.Println(note)
	}
	return 0
}
