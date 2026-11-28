// Command dev-code-proxy-app is the menu-bar app for dcp: a native menu that
// shows and switches sharing online (the local HTTPS proxy shares; with no proxy
// on this machine the app shares itself, through core.Controller), lists the
// https://<name>.localhost apps of this machine with their links and what they
// cost, stops one the way `dcp stop` does, and holds every setting of the
// shared ~/.dcp/config.json.
//
//	go build -o dcp-app . && ./dcp-app
package main

import (
	"log"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/meabed/dev-code-proxy/core"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	appName = "Dev Code Proxy"
	docsURL = "https://dev-code-proxy.com/desktop"
	every   = 3 * time.Second // the menu refreshes this often
)

type ui struct {
	app  *application.App
	tray *application.SystemTray
	menu *liveMenu
	ctl  *core.Controller

	mu     sync.Mutex
	cfg    core.Config
	health core.TailscaleHealth
	update appUpdate
	local  core.LocalState
	online map[int]core.ProcessStats
	busy   string    // "Starting…" or "Stopping…" while the app's own share switches
	tried  time.Time // the app's own share last tried to start

	localMeter, onlineMeter core.ProcessMeter
	wake                    chan struct{}
}

func main() {
	cfg, _, _, err := core.LoadConfig()
	if err != nil {
		log.Printf("config: %v (using defaults)", err)
	}
	app := application.New(application.Options{
		Name:        appName,
		Description: "Share local dev servers online through Tailscale and Cloudflare, and see the https://*.localhost apps of this machine.",
		Icon:        iconRunning,
		Mac:         application.MacOptions{ActivationPolicy: application.ActivationPolicyAccessory}, // menu bar only, no Dock icon
	})
	u := &ui{app: app, ctl: core.NewController(), cfg: cfg, wake: make(chan struct{}, 1)}
	u.tray = app.SystemTray.New()
	u.tray.SetTemplateIcon(iconIdle)
	u.menu = &liveMenu{tray: u.tray}
	u.ctl.OnChange(u.refreshSoon)

	go u.loop()
	go func() { // updates: at launch, then twice a day
		for {
			info := fetchUpdate()
			u.mu.Lock()
			u.update = info
			u.mu.Unlock()
			u.refreshSoon()
			time.Sleep(12 * time.Hour)
		}
	}()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// loop reads everything the menu shows, then puts it on screen; every few
// seconds, and at once after an action.
func (u *ui) loop() {
	t := time.NewTicker(every)
	defer t.Stop()
	var healthAt time.Time
	for {
		if time.Since(healthAt) > 10*time.Second {
			h := core.CheckTailscale()
			u.mu.Lock()
			u.health = h
			u.mu.Unlock()
			healthAt = time.Now()
		}
		u.readConfig()
		local := core.LocalStatus(&u.localMeter)
		u.reconcile(local)
		pv := u.providers(local)
		var pids []int
		for _, p := range pv {
			for _, a := range p.Apps {
				pids = append(pids, a.PID)
			}
		}
		online := u.onlineMeter.Measure(pids)
		u.mu.Lock()
		u.local, u.online = local, online
		u.mu.Unlock()

		rows := u.rows(pv)
		application.InvokeSync(func() {
			u.menu.show(rows)
			u.showIcon(pv)
		})
		select {
		case <-t.C:
		case <-u.wake:
		}
	}
}

func (u *ui) refreshSoon() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

// readConfig follows config.json, so `dcp configure` shows up in the menu.
func (u *ui) readConfig() {
	cfg, _, _, err := core.LoadConfig()
	if err != nil {
		return
	}
	u.mu.Lock()
	u.cfg = cfg
	u.mu.Unlock()
}

func (u *ui) opts() core.Options {
	u.mu.Lock()
	defer u.mu.Unlock()
	return core.OptionsFromConfig(u.cfg)
}

func (u *ui) setBusy(what string) {
	u.mu.Lock()
	u.busy = what
	u.mu.Unlock()
	u.refreshSoon()
}

func (u *ui) showIcon(pv []core.Provider) {
	var online, problems []string
	apps := 0
	for _, p := range pv {
		if p.On && p.Online {
			online = append(online, p.Name)
			apps = max(apps, len(p.Apps))
		}
		if p.On && !p.Online && p.Problem != "" {
			problems = append(problems, p.Name+": "+p.Problem)
		}
	}
	if len(online) > 0 {
		u.tray.SetIcon(iconRunning)
		tip := appName + ": " + plural(apps, "app") + " online through " + strings.Join(online, " and ")
		if len(problems) > 0 {
			tip += "\n" + strings.Join(problems, "\n")
		}
		u.tray.SetTooltip(tip)
		return
	}
	u.tray.SetTemplateIcon(iconIdle)
	u.tray.SetTooltip(appName + ": not shared online")
}

// providers is sharing online as the menu shows it: the local HTTPS proxy's
// providers, or (no proxy here) Tailscale through the app's own share.
func (u *ui) providers(local core.LocalState) []core.Provider {
	if local.Proxy.Running {
		return local.Providers
	}
	u.mu.Lock()
	cfg := u.cfg
	u.mu.Unlock()
	ts := core.Provider{Name: "tailscale", On: cfg.Tailscale, Public: !cfg.Private, Enable: "dcp tailscale on"}
	st := u.ctl.Status()
	ts.Online, ts.Base = st.Running, st.PublicBase
	if st.Err != "" {
		ts.Problem, ts.Fix = st.Err, "dcp doctor"
	}
	for _, s := range st.Services {
		ts.Apps = append(ts.Apps, core.SharedApp{Slug: s.Slug, Port: s.Port, PID: s.PID, Runtime: s.Runtime, Dir: s.Dir, URL: s.URL, Public: ts.Public && s.Share != "private"})
	}
	cf := core.Provider{Name: "cloudflare", On: cfg.Cloudflare, Public: true, Problem: "the local HTTPS proxy runs the tunnel, and this machine has none", Fix: "dcp service install"}
	if !cfg.Cloudflare {
		cf.Problem, cf.Fix, cf.Enable = "", "", "dcp cloudflare on --zone example.com --env-file .env"
	}
	return []core.Provider{ts, cf}
}

// reconcile runs the app's own Tailscale share when it is on and no local
// HTTPS proxy shares (no boot service here), and stops it otherwise. A failed
// start is tried again after a minute.
func (u *ui) reconcile(local core.LocalState) {
	u.mu.Lock()
	want, busy, tried := u.cfg.Tailscale && !local.Proxy.Running, u.busy, u.tried
	u.mu.Unlock()
	switch {
	case busy != "":
	case want && !u.ctl.Running() && time.Since(tried) > time.Minute:
		u.mu.Lock()
		u.tried = time.Now()
		u.mu.Unlock()
		go func() {
			u.setBusy("Starting…")
			if err := u.ctl.Start(u.opts()); err != nil {
				log.Printf("share: %v", err)
			}
			u.setBusy("")
		}()
	case !want && u.ctl.Running():
		go func() {
			u.setBusy("Stopping…")
			_ = u.ctl.Stop()
			u.setBusy("")
		}()
	}
}

// setProvider turns a provider on or off: the proxy (or the app) follows.
func (u *ui) setProvider(name string, on bool) {
	u.mu.Lock()
	u.tried = time.Time{}
	u.mu.Unlock()
	u.save(func(c *core.Config) {
		if name == "cloudflare" {
			c.Cloudflare = on
		} else {
			c.Tailscale = on
		}
	})
}

// save writes a changed config. The local HTTPS proxy reads it as it changes;
// the app's own share (no proxy here) restarts when a setting it uses changed.
func (u *ui) save(change func(*core.Config)) {
	u.mu.Lock()
	old := u.cfg
	cfg := old
	change(&cfg)
	u.cfg = cfg
	u.mu.Unlock()
	if _, err := core.SaveConfig(cfg); err != nil {
		u.fail("Could not save the settings", err.Error())
		return
	}
	if onlineSettings(old) != onlineSettings(cfg) && u.ctl.Running() {
		u.setBusy("Restarting…")
		_ = u.ctl.Stop()
		if err := u.ctl.Start(u.opts()); err != nil {
			log.Printf("restart: %v", err)
		}
		u.setBusy("")
	}
	u.refreshSoon()
}

// onlineSettings is cfg without the local HTTPS proxy's own settings.
func onlineSettings(cfg core.Config) core.Config {
	cfg.Tailscale, cfg.Cloudflare, cfg.CloudflareZone, cfg.CloudflareHost = false, false, "", ""
	cfg.Discover, cfg.LocalDashboard, cfg.LocalCatchAll, cfg.LocalRequestLog, cfg.AutoUpdate = false, false, false, "", false
	return cfg
}

func (u *ui) quit() {
	_ = u.ctl.Stop()
	u.app.Quit()
}

func (u *ui) open(target string) {
	if err := u.app.Browser.OpenURL(target); err != nil {
		u.fail("Could not open "+target, err.Error())
	}
}

func (u *ui) reveal(dir string) {
	if err := u.app.Browser.OpenFile(dir); err != nil {
		u.fail("Could not open "+dir, err.Error())
	}
}

func (u *ui) copy(text string) { u.app.Clipboard.SetText(text) }

// fail shows what went wrong in a native alert.
func (u *ui) fail(title, msg string) {
	application.InvokeAsync(func() {
		u.app.Dialog.Warning().SetTitle(title).SetMessage(msg).Show()
	})
}

// folderLabel is how this OS names its file browser.
func folderLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "Show in Finder"
	case "windows":
		return "Show in Explorer"
	default:
		return "Open Folder"
	}
}

// reload is dcp reload: settings read again, dev servers looked for now.
func (u *ui) reload() {
	if _, err := core.ReloadLocalProxy(); err != nil {
		u.fail("Could not rescan", err.Error())
	}
	u.refreshSoon()
}

// restart is dcp restart, then says what serves now.
func (u *ui) restart() {
	now, err := core.RestartLocalProxy()
	if err != nil {
		u.fail("Could not restart the local proxy", err.Error())
		return
	}
	u.refreshSoon()
	application.InvokeAsync(func() {
		u.app.Dialog.Info().SetTitle("Local proxy restarted").SetMessage(now + " now serves https://*.localhost.").Show()
	})
}
