package core

// The commands for apps and sharing online. Every one can be run again with
// the same result, asks nothing without a terminal, prints progress on stderr
// and its result on stdout (--json for scripts and agents), exits 0 when all is
// well, 1 when something is not (each problem with its fix and a docs link),
// and 2 on a usage mistake.
//
//   dcp status [--json] [--watch]          everything at a glance: local HTTPS, Tailscale, Cloudflare, apps
//   dcp tailscale [status|on|off]          [--tailnet|--public] [--https-port 443]
//   dcp cloudflare [status|on|off|sync]    on: --zone example.com [--env-file .env | --token-stdin] [--host '{app}-{machine}']
//                                          off: [--purge] (the tunnel and its DNS records) [--forget] (the credentials)
//                                          on --zone <another zone> moves: the links come up there, then dcp's records leave the old zone
//   dcp cloudflare clean [--zone z]        remove this machine's leftover records (and a tunnel in another account) from a zone
//   dcp check [--json]                     open every link from the outside: DNS, certificate, answer
//   dcp ls [pattern] [--json]              one line per app and link: local, tailscale, cloudflare
//   dcp url <app> [--tailscale|--cloudflare|--local]
//   dcp open <app> [--tailscale|--cloudflare|--local]

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

func tailscaleSet(action string, argv []string, asJSON bool) int {
	cfg, _, _, _ := LoadConfig()
	fs := flag.NewFlagSet("tailscale", flag.ContinueOnError)
	fs.Usage = providerUsage
	tailnet := fs.Bool("tailnet", false, "your tailnet only (Tailscale Serve)")
	public := fs.Bool("public", false, "anyone with a link (Tailscale Funnel)")
	httpsPort := fs.Int("https-port", cfg.HTTPSPort, "the links' HTTPS port (Funnel: 443, 8443, 10000)")
	if code, stop := parseFlags(fs, argv); stop {
		return code
	}
	switch {
	case action == "off":
		return applyShare(asJSON, func(c *Config) { c.Tailscale = false })
	case action != "on":
		providerUsage()
		return 2
	case *tailnet && *public:
		fmt.Fprintln(os.Stderr, "dcp tailscale on: --tailnet or --public, not both")
		return 2
	case !*tailnet && *httpsPort != 443 && *httpsPort != 8443 && *httpsPort != 10000 && !cfg.Private:
		fmt.Fprintf(os.Stderr, "dcp tailscale on: Funnel serves only on 443, 8443 or 10000, not %d\n", *httpsPort)
		return 2
	}
	return applyShare(asJSON, func(c *Config) {
		c.Tailscale, c.HTTPSPort = true, *httpsPort
		if *tailnet || *public {
			c.Private = *tailnet
		}
	})
}

func cloudflareSet(action string, argv []string, asJSON bool) int {
	cfg, _, _, _ := LoadConfig()
	fs := flag.NewFlagSet("cloudflare", flag.ContinueOnError)
	fs.Usage = providerUsage
	zone := fs.String("zone", cfg.CloudflareZone, "the domain the links are under (a zone in your Cloudflare account)")
	host := fs.String("host", cmpOr(cfg.CloudflareHost, "{app}-{machine}"), "each app's hostname under the zone: {app} and {machine} are filled in")
	envFile := fs.String("env-file", "", "read CLOUDFLARE_API_TOKEN (or CLOUDFLARE_API_KEY and CLOUDFLARE_EMAIL) from this file")
	tokenStdin := fs.Bool("token-stdin", false, "read the API token from stdin")
	purge := fs.Bool("purge", false, "off: also delete the tunnel and the DNS records dcp made")
	forget := fs.Bool("forget", false, "off: also delete the saved credentials")
	if code, stop := parseFlags(fs, argv); stop {
		return code
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	step := func(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) } // progress on stderr: stdout stays the result
	switch action {
	case "sync": // now, instead of within 5 minutes: the tunnel, its DNS records, the connector
		step("→ syncing with Cloudflare: the tunnel, a DNS record per app, the connector…")
		if _, err := ReloadLocalProxy(); err != nil {
			step("✗ %v", err)
			return 1
		}
		waitShareSettled(dir, cfg, 30*time.Second)
		return printProviders(asJSON)
	case "off":
		code := applyShare(asJSON && !*purge, func(c *Config) { c.Cloudflare = false })
		if code == 0 && *purge {
			code = purgeStep(dir, cfg, step)
		}
		if code == 0 && *forget {
			if err := ForgetCloudflare(); err != nil {
				step("✗ forgetting the credentials: %v", err)
				return 1
			}
			step("✓ deleted the saved Cloudflare credentials (%s)", secretsPath(dir))
		}
		return code
	case "clean":
		return cleanStep(dir, cfg, strings.TrimSuffix(strings.TrimSpace(*zone), "."), asJSON, step)
	case "on":
	default:
		providerUsage()
		return 2
	}

	*zone = strings.TrimSuffix(strings.TrimSpace(*zone), ".")
	if *zone == "" {
		step("✗ dcp cloudflare on: which domain? --zone example.com (a zone in your Cloudflare account)\n  help: %s", docsCloudflare)
		return 2
	}
	probe := cfg
	probe.CloudflareZone, probe.CloudflareHost = *zone, *host
	if _, err := cloudflareHostname(probe, "app", "machine"); err != nil {
		step("✗ --host: %v\n  help: %s", err, docsCloudflare)
		return 2
	}

	// 1. The credentials: --token-stdin, --env-file, the environment, else what is saved.
	auth, from := cloudflareAuth(dir), "~/.dcp/secrets.json or the environment"
	switch {
	case *tokenStdin:
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		auth, from = cfAuth{Token: strings.TrimSpace(line)}, "stdin"
	case *envFile != "":
		env, err := readEnvFile(*envFile)
		if err != nil {
			step("✗ --env-file: %v", err)
			return 1
		}
		auth, from = authFrom(func(k string) string { return env[k] }), *envFile
	}
	if !auth.ok() {
		step("✗ no Cloudflare credentials in %s\n  Create a token at %s with %s for %s, then:\n  dcp cloudflare on --zone %s --env-file <file with CLOUDFLARE_API_TOKEN>\n  help: %s", from, tokenPage, tokenPermission, *zone, *zone, docsCloudflareToken)
		return 1
	}

	// 2. Which of them can manage tunnels and DNS in the zone.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var kinds []string
	if auth.Token != "" {
		kinds = append(kinds, "token")
	}
	if auth.Key != "" && auth.Email != "" {
		kinds = append(kinds, "key")
	}
	var use cfAuth
	var z cfZone
	var lastErr error
	for _, k := range kinds {
		try := auth.only(k)
		step("→ checking the %s from %s: zone %s, its tunnels and DNS…", try.kind(), from, *zone)
		if z, lastErr = newCFClient(try).checkAccess(ctx, *zone); lastErr == nil {
			use = try
			break
		}
		step("  ✗ %v", lastErr)
	}
	if !use.ok() {
		problem, fix, docs := cloudflareProblem(lastErr, *zone)
		step("✗ %s\n  fix: %s\n  help: %s", problem, fix, docs)
		return 1
	}
	step("✓ %s works: zone %s (%s) in the account %s", use.kind(), z.Name, z.Status, cmpOr(z.Account.Name, z.Account.ID))

	// 3. Saved: the credentials that work, readable only by you; the settings in config.json.
	s := secrets{CloudflareToken: use.Token, CloudflareKey: use.Key, CloudflareEmail: use.Email}
	if s != loadSecrets(dir) {
		if err := saveSecrets(dir, s); err != nil {
			step("✗ saving the credentials: %v", err)
			return 1
		}
		step("✓ saved them to %s (only you can read it)", secretsPath(dir))
	}
	if _, err := SaveConfig(func() Config {
		c := cfg
		c.Cloudflare, c.CloudflareZone, c.CloudflareHost = true, *zone, *host
		return c
	}()); err != nil {
		step("✗ saving the config: %v", err)
		return 1
	}
	machine := machineLabel()
	example, _ := cloudflareHostname(probe, "web", machine)
	step("✓ cloudflare on: every app at %s.%s (e.g. https://%s)", strings.NewReplacer("{app}", "<app>", "{machine}", machine).Replace(*host), *zone, example)

	// 4. The proxy brings it online: the tunnel, a DNS record per app, the connector.
	if _, running := runningProxy(dir); !running {
		step("✗ the local HTTPS proxy runs the tunnel, and it is not running\n  fix: dcp service install\n  help: %s", docsSite+"/installation")
		return 1
	}
	step("→ the local HTTPS proxy sets up the tunnel dcp-%s, a DNS record per app and the connector (dcp logs -f shows each step)…", machine)
	ps := waitCloudflare(dir, 90*time.Second, func(ps *providerState) {
		switch {
		case ps.Problem != "":
			step("  ✗ %s\n    fix: %s\n    help: %s", ps.Problem, ps.Fix, ps.Docs)
		case ps.Detail != "":
			step("  ✓ %s, %s", ps.Detail, plural(len(ps.Apps), "app"))
		}
	})
	if ps == nil || ps.Problem != "" {
		return printProviders(asJSON)
	}

	// A new zone: the links are up there, so dcp's records leave the old one
	// (and the old tunnel, when the new zone is in another account).
	if old := cfg.CloudflareZone; old != "" && old != *zone {
		step("→ moving from %s to %s: removing dcp's DNS records from %s…", old, *zone, old)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		res, err := cleanCloudflare(ctx, use, old, z.Account.ID, nil)
		cancel()
		if err != nil {
			problem, fix, docs := cloudflareProblem(err, old)
			step("  ✗ %s\n    fix: %s, then: dcp cloudflare clean --zone %s\n    help: %s", problem, fix, old, docs)
		} else {
			step("  ✓ removed %s from %s%s", plural(len(res.Records), "DNS record"), old, tunnelNote(res))
		}
	}

	// 5. Each link from the outside: DNS, the certificate, the answer.
	if len(ps.Apps) > 0 {
		step("→ checking each link from the outside (DNS via 1.1.1.1, the certificate, the answer); new records take up to a minute…")
	}
	for _, a := range ps.Apps {
		c := waitLink(context.Background(), a.URL, 2*time.Minute, func(c linkCheck) {
			if c.Step != "ok" {
				step("  %s", c.describe())
			}
		})
		step("  %s", c.describe())
	}
	return printProviders(asJSON)
}

// waitCloudflare waits for the proxy's Cloudflare share to be online or name a
// problem that stays, reporting each new state.
func waitCloudflare(dir string, d time.Duration, report func(*providerState)) *providerState {
	since := time.Now()
	var last string
	var ps *providerState
	for deadline := since.Add(d); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		st, ok := readOnline(dir)
		if fi, err := os.Stat(onlinePath(dir)); !ok || err != nil || fi.ModTime().Before(since) || st.Cloudflare == nil {
			continue
		}
		ps = st.Cloudflare
		if state := ps.Problem + ps.Detail; state != last {
			report(ps)
			last = state
		}
		if ps.Problem == "" && strings.Contains(ps.Detail, "healthy") {
			return ps
		}
		if ps.Problem != "" && time.Since(since) > 20*time.Second {
			return ps // it keeps trying; the fix is printed
		}
	}
	return ps
}

// applyShare saves a sharing change, waits for the proxy to apply it, and says
// how it went.
func applyShare(asJSON bool, change func(*Config)) int {
	cfg, _, _, _ := LoadConfig()
	change(&cfg)
	if _, err := SaveConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "✗ saving the config:", err)
		return 1
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, running := runningProxy(dir); running {
		waitShareSettled(dir, cfg, 45*time.Second)
	}
	return printProviders(asJSON)
}

// waitShareSettled waits until each provider the config turns on is online or
// names a problem, and each one it turns off is gone.
func waitShareSettled(dir string, cfg Config, d time.Duration) {
	since := time.Now()
	for deadline := since.Add(d); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		st, ok := readOnline(dir)
		if !ok {
			if !sharingOn(cfg) {
				return
			}
			continue
		}
		if fi, err := os.Stat(onlinePath(dir)); err != nil || fi.ModTime().Before(since) {
			continue // not looked since the change
		}
		settled := func(on bool, ps *providerState) bool {
			return !on && ps == nil || on && ps != nil && (ps.Problem != "" || ps.Base != "")
		}
		if settled(cfg.Tailscale, st.Tailscale) && settled(cfg.Cloudflare, st.Cloudflare) {
			return
		}
	}
}

// waitConnectorGone waits a moment for the proxy to stop cloudflared.
func waitConnectorGone(dir string) {
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		if st, ok := readOnline(dir); !ok || st.Cloudflare == nil {
			return
		}
	}
}

// printProviders prints sharing online per provider; 1 when one that is on is not online.
func printProviders(asJSON bool) int {
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	st := readShareStatus(dir)
	if asJSON {
		b, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(b))
	} else {
		for _, p := range st.List() {
			switch {
			case !p.On:
				fmt.Printf("  %-11s off          %s turns it on\n", p.Name, p.Enable)
			case p.Online:
				who := "anyone with a link"
				if p.Access == "tailnet" {
					who = "your tailnet only"
				}
				fmt.Printf("✓ %-11s online       %s, %s (%s)\n", p.Name, p.Base, who, plural(p.Apps, "app"))
			case p.Problem != "":
				fmt.Printf("✗ %-11s not online   %s\n                           fix:  %s\n                           help: %s\n", p.Name, p.Problem, p.Fix, p.Docs)
			default:
				fmt.Printf("… %-11s starting\n", p.Name)
			}
			if p.Name == providerCloudflare && (p.On || p.Zone != "") {
				detail := []string{"credentials: " + p.Credentials}
				if p.Zone != "" {
					detail = append(detail, "zone: "+p.Zone)
				}
				if p.Tunnel != "" {
					detail = append(detail, "tunnel "+p.Tunnel)
				}
				if !p.SyncedAt.IsZero() {
					detail = append(detail, fmt.Sprintf("%s, synced %s ago", plural(len(p.Records), "DNS record"), shortDuration(time.Since(p.SyncedAt))))
				}
				for _, d := range detail {
					fmt.Printf("                           %s\n", d)
				}
			}
		}
		fmt.Println("Details: dcp tailscale, dcp cloudflare · every app with its links: dcp ls" + boardNote(", or %s"))
	}
	if !st.ok() {
		return 1
	}
	return 0
}

// appLinkRow is one of an app's links, for dcp ls and dcp url.
type appLinkRow struct {
	Name     string `json:"name"`
	Port     int    `json:"port"`
	PID      int    `json:"pid"`
	Source   string `json:"source"` // run or found
	Dir      string `json:"dir"`
	Provider string `json:"provider"` // local, tailscale, cloudflare
	URL      string `json:"url"`
	State    string `json:"state"` // up, online, not shared, exited
	Public   bool   `json:"public"`
}

// linkRows is every app's links, those matching pattern (a substring of the
// name, folder or a URL; "" for all).
func linkRows(pattern string) ([]appLinkRow, []string, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, nil, err
	}
	_, routes, notes := currentRoutes(dir)
	links, _, _ := appLinks(dir, routes)
	var rows []appLinkRow
	for _, rt := range routes {
		base := appLinkRow{Name: rt.Name, Port: rt.Port, PID: rt.PID, Source: rt.Source, Dir: rt.Dir}
		local := base
		// Its state as it is now: the process gone, running but not taking
		// connections on its port, or up.
		local.Provider, local.URL, local.State = "local", openedURL(rt.URL(), rt.Dir), "up"
		switch {
		case !pidRunning(rt.PID):
			local.State = "exited"
		case !portAnswers(rt.Port):
			local.State = "not listening"
		}
		app := []appLinkRow{local}
		for _, p := range []struct {
			name string
			l    *onlineLink
		}{{providerTailscale, links[rt.Port].Tailscale}, {providerCloudflare, links[rt.Port].Cloudflare}} {
			if p.l == nil {
				continue
			}
			r := base
			r.Provider, r.URL, r.Public, r.State = p.name, openedURL(p.l.URL, rt.Dir), p.l.Public, "online"
			switch {
			case !p.l.Shared:
				r.State = "not shared"
			case local.State != "up":
				r.State = "app down" // the link is there; the app behind it does not answer
			}
			app = append(app, r)
		}
		if pattern == "" || slices.ContainsFunc(app, func(r appLinkRow) bool {
			return strings.Contains(r.Name, pattern) || strings.Contains(r.Dir, pattern) || strings.Contains(r.URL, pattern)
		}) {
			rows = append(rows, app...)
		}
	}
	return rows, notes, nil
}

func cmdLs(argv []string) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if code, stop := parseFlags(fs, argv); stop {
		return code
	}
	pattern := strings.Join(fs.Args(), " ")
	rows, notes, err := linkRows(pattern)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *asJSON {
		if rows == nil {
			rows = []appLinkRow{}
		}
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if len(rows) == 0 {
		if pattern != "" {
			fmt.Printf("No app matches %q: dcp ls lists them all.\n", pattern)
			return 1
		}
		fmt.Println("No apps are running. Start a dev server as usual: dcp finds it and serves it at https://<folder>.localhost")
		fmt.Println("(name it with .dcp.json { \"name\": \"api.acme\" }), or run one through dcp: dcp run <name> -- '<command>'.")
	} else {
		// One line per link, the app's links together: open or copy the URL as it is.
		t := table{head: []string{"NAME", "PORT", "PROVIDER", "STATE", "URL"}}
		for i, r := range rows {
			if i == 0 || rows[i-1].Name != r.Name {
				t.gap()
			}
			state := r.State
			if r.Provider == providerTailscale && !r.Public {
				state += ", tailnet"
			}
			stateTone := green
			if r.State != "up" && r.State != "online" {
				stateTone = amber
			}
			t.add(cl(r.Name, bold), cl(fmt.Sprint(r.Port), dim), cl(r.Provider, dim), cl(state, stateTone), cl(r.URL, linkTone(r.Provider, r.State)))
		}
		t.print("")
	}
	for _, n := range notes {
		fmt.Println("note: " + n)
	}
	if dir, err := stateDir(); err == nil {
		for _, p := range readShareStatus(dir).List() {
			if p.On && !p.Online && p.Problem != "" {
				fmt.Printf("note: %s is not online: %s (fix: %s)\n", p.Name, p.Problem, p.Fix)
			}
		}
	}
	return 0
}

// pickLink is app's URL through provider ("" for the best: Cloudflare, then
// Tailscale, then local), from rows.
func pickLink(rows []appLinkRow, app, provider string) (appLinkRow, error) {
	var mine []appLinkRow
	for _, r := range rows {
		if r.Name == app {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		var names []string
		for _, r := range rows {
			if r.Provider == "local" {
				names = append(names, r.Name)
			}
		}
		return appLinkRow{}, fmt.Errorf("no app %q; running: %s", app, strings.Join(names, ", "))
	}
	order := []string{providerCloudflare, providerTailscale, "local"}
	if provider != "" {
		order = []string{provider}
	}
	for _, p := range order {
		for _, r := range mine {
			if r.Provider == p && (r.State == "online" || r.State == "up" || provider != "") {
				return r, nil
			}
		}
	}
	return appLinkRow{}, fmt.Errorf("%s has no %s link: dcp status shows why", app, provider)
}

// linkFlags parses dcp url / dcp open: <app> and one of --local, --tailscale, --cloudflare.
func linkFlags(name string, argv []string) (app, provider string, code int) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	local := fs.Bool("local", false, "https://<app>.localhost")
	ts := fs.Bool("tailscale", false, "its Tailscale link")
	cf := fs.Bool("cloudflare", false, "its Cloudflare link")
	var args []string
	for len(argv) > 0 { // flags may follow the app
		if c, stop := parseFlags(fs, argv); stop {
			return "", "", c
		}
		if fs.NArg() == 0 {
			break
		}
		args, argv = append(args, fs.Arg(0)), fs.Args()[1:]
	}
	if len(args) != 1 {
		fmt.Fprintf(os.Stderr, "usage: dcp %s <app> [--local|--tailscale|--cloudflare]\n", name)
		return "", "", 2
	}
	switch {
	case *cf:
		provider = providerCloudflare
	case *ts:
		provider = providerTailscale
	case *local:
		provider = "local"
	}
	return args[0], provider, -1
}

func cmdURL(argv []string) int {
	app, provider, code := linkFlags("url", argv)
	if code >= 0 {
		return code
	}
	rows, _, err := linkRows("")
	if err == nil {
		var r appLinkRow
		if r, err = pickLink(rows, app, provider); err == nil {
			fmt.Println(r.URL)
			if r.State == "not shared" {
				fmt.Fprintln(os.Stderr, "note: not online yet: dcp status shows why")
				return 1
			}
			return 0
		}
	}
	fmt.Fprintln(os.Stderr, "dcp url:", err)
	return 1
}

func cmdOpen(argv []string) int {
	app, provider, code := linkFlags("open", argv)
	if code >= 0 {
		return code
	}
	rows, _, err := linkRows("")
	var r appLinkRow
	if err == nil {
		r, err = pickLink(rows, app, provider)
	}
	if err == nil && r.State == "not shared" {
		err = errors.New(r.URL + " is not online yet: dcp status shows why")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dcp open:", err)
		return 1
	}
	// Windows: rundll32, not cmd /c start, whose parsing would read & and | in a URL.
	opener := map[string][]string{"darwin": {"open"}, "windows": {"rundll32", "url.dll,FileProtocolHandler"}}[runtime.GOOS]
	if opener == nil {
		opener = []string{"xdg-open"}
	}
	if err := exec.Command(opener[0], append(opener[1:], r.URL)...).Start(); err != nil {
		fmt.Fprintln(os.Stderr, "dcp open:", err, "—", r.URL)
		return 1
	}
	fmt.Println(r.URL)
	return 0
}

// cmdCheck opens every link online from the outside: DNS, certificate, answer.
func cmdCheck(argv []string) int {
	asJSON := slices.Contains(argv, "--json")
	checks := CheckLinks()
	if len(checks) == 0 {
		fmt.Fprintln(os.Stderr, "nothing is online to check: dcp status shows why")
		return 1
	}
	if asJSON {
		b, _ := json.MarshalIndent(checks, "", "  ")
		fmt.Println(string(b))
	}
	failed := false
	t := table{head: []string{"", "URL", "RESULT"}}
	for _, c := range checks {
		// Summary is "✓ <url>  <result>": the mark and the result in their own columns.
		mark, result := cl("✓", green), strings.TrimSpace(strings.TrimPrefix(c.Summary[strings.Index(c.Summary, " ")+1:], c.URL))
		if !c.OK {
			mark = cl(strings.Fields(c.Summary)[0], red)
		}
		t.add(mark, cl(c.URL, blue), cl(result, plain))
		failed = failed || !c.OK
	}
	if !asJSON {
		t.print("")
	}
	if failed {
		return 1
	}
	return 0
}

// cleanStep removes this machine's leftovers from zone (the current one when
// empty): every DNS record dcp made there except the links it serves now, and
// its tunnel there if that is in another account than the one sharing now.
func cleanStep(dir string, cfg Config, zone string, asJSON bool, step func(string, ...any)) int {
	zone = cmpOr(zone, cfg.CloudflareZone)
	auth := cloudflareAuth(dir)
	if zone == "" || !auth.ok() {
		step("✗ nothing to clean: no Cloudflare zone or credentials\n  fix: dcp cloudflare clean --zone example.com (with credentials saved by dcp cloudflare on)\n  help: %s", docsCloudflare)
		return 1
	}
	var keep []string
	keepAccount := ""
	if st, ok := loadCloudflareState(dir); ok && cfg.Cloudflare && st.Zone == cfg.CloudflareZone {
		keepAccount = st.Account
		if zone == st.Zone {
			keep = st.Records // the links served now stay
		}
	}
	step("→ looking for this machine's records in %s (commented \"dcp %s\", or pointing at its tunnel)…", zone, machineLabel())
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := cleanCloudflare(ctx, auth, zone, keepAccount, keep)
	if err != nil {
		problem, fix, docs := cloudflareProblem(err, zone)
		step("✗ %s\n  fix: %s\n  help: %s", problem, fix, docs)
		return 1
	}
	if asJSON {
		printJSON(res)
		return 0
	}
	for _, r := range res.Records {
		step("  - %s", r)
	}
	step("✓ removed %s from %s%s", plural(len(res.Records), "DNS record"), zone, tunnelNote(res))
	if len(keep) > 0 {
		step("  kept the %s served now", plural(len(keep), "link"))
	}
	return 0
}

func tunnelNote(res cleaned) string {
	if res.Tunnel == "" {
		return ""
	}
	return ", and the tunnel " + res.Tunnel + " there"
}

// purgeStep deletes the tunnel and its DNS records, saying what it does.
func purgeStep(dir string, cfg Config, step func(string, ...any)) int {
	auth := cloudflareAuth(dir)
	if !auth.ok() || cfg.CloudflareZone == "" {
		step("✗ nothing to purge: no Cloudflare zone or credentials")
		return 1
	}
	step("→ waiting for the proxy to stop the connector…")
	waitConnectorGone(dir)
	step("→ deleting the tunnel dcp-%s and its DNS records in %s…", machineLabel(), cfg.CloudflareZone)
	n, err := PurgeCloudflare()
	if err != nil {
		problem, fix, docs := cloudflareProblem(err, cfg.CloudflareZone)
		step("✗ purge: %s\n  fix: %s\n  help: %s", problem, fix, docs)
		return 1
	}
	step("✓ deleted the tunnel dcp-%s and %s", machineLabel(), plural(n, "DNS record"))
	return 0
}

// PurgeCloudflare deletes the tunnel dcp-<machine> and the DNS records that
// point at it, and returns how many records it deleted. Cloudflare sharing
// should be off first (the connector stops within seconds).
func PurgeCloudflare() (int, error) {
	dir, err := stateDir()
	if err != nil {
		return 0, err
	}
	cfg, _, _, _ := LoadConfig()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	n, err := purgeCloudflare(ctx, cfg, cloudflareAuth(dir))
	if err == nil {
		_ = os.Remove(cloudflareStatePath(dir))
		appLog().Info("cloudflare: tunnel and DNS records deleted", "records", n)
	}
	return n, err
}

// ForgetCloudflare deletes the saved Cloudflare credentials.
func ForgetCloudflare() error {
	dir, err := stateDir()
	if err != nil {
		return err
	}
	s := loadSecrets(dir)
	s.CloudflareToken, s.CloudflareKey, s.CloudflareEmail = "", "", ""
	if s == (secrets{}) {
		if err := os.Remove(secretsPath(dir)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return saveSecrets(dir, s)
}

// LinkCheck is one link opened from the outside, for the desktop app.
type LinkCheck struct {
	URL     string
	OK      bool
	Summary string // ✓ … 200 · certificate …, or what failed
}

// CheckLinks opens every link online from the outside: DNS, certificate, answer.
func CheckLinks() []LinkCheck {
	dir, err := stateDir()
	if err != nil {
		return nil
	}
	st, _ := readOnline(dir)
	var urls []string
	for _, ps := range []*providerState{st.Tailscale, st.Cloudflare} {
		if ps.online() {
			for _, a := range ps.Apps {
				urls = append(urls, openedURL(a.URL, a.Dir))
			}
		}
	}
	out := make([]LinkCheck, len(urls))
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			c := checkLink(ctx, u)
			out[i] = LinkCheck{URL: u, OK: c.Step == "ok", Summary: c.describe()}
		})
	}
	wg.Wait()
	return out
}

// portAnswers says whether something on this machine takes connections on port
// (IPv4 or IPv6 loopback), the way the proxies reach an app.
func portAnswers(port int) bool {
	for _, host := range []string{"127.0.0.1", "::1"} {
		if c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 300*time.Millisecond); err == nil {
			_ = c.Close()
			return true
		}
	}
	return false
}
