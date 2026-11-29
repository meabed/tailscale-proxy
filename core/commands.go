package core

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
)

func cmdConfigure(argv []string) int {
	cfg, _, _, _ := LoadConfig()
	fs := flag.NewFlagSet("configure", flag.ContinueOnError)
	fs.StringVar(&cfg.Ports, "ports", cfg.Ports, "port range or single port to scan")
	fs.BoolVar(&cfg.All, "all", cfg.All, "include all listeners")
	fs.StringVar(&cfg.Runtimes, "runtimes", cfg.Runtimes, "comma-separated runtimes")
	fs.StringVar(&cfg.Bind, "bind", cfg.Bind, "proxy listen address")
	fs.IntVar(&cfg.Port, "port", cfg.Port, "local proxy HTTP port")
	fs.IntVar(&cfg.Interval, "interval", cfg.Interval, "re-scan period (seconds)")
	fs.IntVar(&cfg.DeregisterCycles, "deregister-cycles", cfg.DeregisterCycles, "missing scans before removal")
	fs.BoolVar(&cfg.LogRequests, "log-requests", cfg.LogRequests, "log each proxied request")
	fs.BoolVar(&cfg.ForwardHost, "forward-host", cfg.ForwardHost, "forward the public host to apps")
	fs.BoolVar(&cfg.MatchSeparators, "match-separators", cfg.MatchSeparators, "match slugs with '-' and '_' interchangeably")
	fs.BoolVar(&cfg.Docker, "docker", cfg.Docker, "also query Docker API for containers")
	fs.StringVar(&cfg.AcceptDNS, "accept-dns", cfg.AcceptDNS, "set Tailscale MagicDNS (true|false) on start; empty = leave it alone")
	fs.BoolVar(&cfg.AutoUpdate, "auto-update", cfg.AutoUpdate, "the local HTTPS proxy installs new releases itself (--auto-update=false to stop)")
	fs.BoolVar(&cfg.Discover, "discover", cfg.Discover, "the local HTTPS proxy serves every dev server it finds at https://<name>.localhost (--discover=false: only dcp run apps)")
	fs.BoolVar(&cfg.LocalDashboard, "dashboard", cfg.LocalDashboard, "the local HTTPS proxy serves its dashboard at https://dcp.localhost (--dashboard=false: no dashboard)")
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
	fmt.Printf("Saved %s:\n%s\n\nRun `dcp` to start with this config.\n", path, out)
	return 0
}

// shareChecks are sharing online, one check per provider.
func shareChecks() []check {
	dir, err := stateDir()
	if err != nil {
		return []check{{Name: "sharing online", Detail: err.Error()}}
	}
	var checks []check
	for _, p := range readShareStatus(dir).List() {
		switch {
		case !p.On:
			checks = append(checks, check{Name: p.Name + ": off", OK: true, Note: p.Enable + " turns it on"})
		case p.Online:
			who := "anyone with a link"
			if p.Access == "tailnet" {
				who = "your tailnet only"
			}
			checks = append(checks, check{Name: fmt.Sprintf("%s: online at %s, %s (%s)", p.Name, p.Base, who, plural(p.Apps, "app")), OK: true})
		case p.Problem != "":
			checks = append(checks, check{Name: p.Name + ": not online: " + p.Problem, Fix: p.Fix})
		default:
			checks = append(checks, check{Name: p.Name + ": starting", OK: true, Note: "the local HTTPS proxy brings it online within seconds"})
		}
	}
	return checks
}

func cmdDoctor(argv []string) int {
	if code, stop := parseFlags(flag.NewFlagSet("doctor", flag.ContinueOnError), argv); stop {
		return code
	}
	cfg, _, _, _ := LoadConfig()
	rng, err := parsePortRange(cfg.Ports)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	mode := modeOf(cfg.Private)
	dcfg := discoverConfig{rng: rng, all: cfg.All, runtimes: parseRuntimes(cfg.Runtimes), docker: cfg.Docker}
	fmt.Println("Sharing online (https://<machine>.<tailnet>.ts.net/<project>/, through Tailscale)")
	exposeOK := printChecks(append(runDoctor(execRunner{}, newDiscoverer(execRunner{}), dcfg, mode), shareChecks()...))
	fmt.Println("\nLocal HTTPS names (https://<name>.localhost: every dev server found, and dcp run apps)")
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
		// What works now, counted: no names to assemble, and where every link is listed.
		dir, _ := stateDir()
		ov := readOverview(dir)
		var online []string
		for _, p := range ov.Providers {
			if p.Online {
				online = append(online, map[string]string{providerTailscale: "Tailscale", providerCloudflare: "Cloudflare"}[p.Name])
			}
		}
		where := ""
		if len(online) > 0 {
			where = ", online through " + strings.Join(online, " and ")
		}
		fmt.Printf("All checks passed: %s at https://<name>.localhost%s.\n", plural(len(ov.Apps), "app"), where)
		fmt.Println("Every link, spelled out: dcp status (or https://dcp.localhost, or dcp status --json for scripts)")
		return 0
	case exposeOK:
		fmt.Println("Sharing online is ready. Local HTTPS names need the fixes above (usually one `dcp service install`).")
	case localOK:
		fmt.Println("Local HTTPS names work" + boardNote(" (%s)") + ". Sharing online needs the Tailscale fixes above.")
	default:
		fmt.Println("Fix the items marked ✗ (each shows its command), then run `dcp doctor` again.")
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
