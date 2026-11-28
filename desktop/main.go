// Command tailscale-proxy-app is the menu-bar app for tsp: a native menu that
// shares dev servers online (it runs core.Controller in-process, no sidecar),
// lists the https://<name>.localhost apps of this machine with what they cost,
// stops one the way `tsp stop` does, and holds every setting of the shared
// ~/.tsp/config.json.
//
//	go build -o tsp-app . && ./tsp-app
package main

import (
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/meabed/tailscale-proxy/core"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	appName = "Tailscale Proxy"
	docsURL = "https://tailscaleproxy.vercel.app/desktop"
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
	busy   string // "Starting…" or "Stopping…" while sharing switches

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
		Description: "Share local dev servers online through Tailscale, and see the https://*.localhost apps of this machine.",
		Icon:        iconRunning,
		Mac:         application.MacOptions{ActivationPolicy: application.ActivationPolicyAccessory}, // menu bar only, no Dock icon
	})
	u := &ui{app: app, ctl: core.NewController(), cfg: cfg, wake: make(chan struct{}, 1)}
	u.tray = app.SystemTray.New()
	u.tray.SetTemplateIcon(iconIdle)
	u.menu = &liveMenu{tray: u.tray}
	u.ctl.OnChange(u.refreshSoon)

	go u.loop()
	if loadPrefs().ShareAtLaunch {
		go u.toggleSharing() // share online at launch, as `tsp` does; the menu shows a failure
	}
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
		st := u.ctl.Status()
		pids := make([]int, 0, len(st.Services))
		for _, s := range st.Services {
			pids = append(pids, s.PID)
		}
		online := u.onlineMeter.Measure(pids)
		u.mu.Lock()
		u.local, u.online = local, online
		u.mu.Unlock()

		rows := u.rows(st)
		application.InvokeSync(func() {
			u.menu.show(rows)
			u.showIcon(st)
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

// readConfig follows config.json, so `tsp configure` shows up in the menu.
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

func (u *ui) showIcon(st core.Status) {
	if st.Running {
		u.tray.SetIcon(iconRunning)
	} else {
		u.tray.SetTemplateIcon(iconIdle)
	}
	tip := appName + ": not sharing online"
	if st.Running {
		tip = appName + ": sharing " + plural(len(st.Services), "app") + " online"
	}
	u.tray.SetTooltip(tip)
}

// toggleSharing starts or stops sharing online.
func (u *ui) toggleSharing() {
	if u.ctl.Running() {
		u.setBusy("Stopping…")
		if err := u.ctl.Stop(); err != nil {
			log.Printf("stop: %v", err)
		}
	} else {
		u.setBusy("Starting…")
		if err := u.ctl.Start(u.opts()); err != nil {
			log.Printf("start: %v", err)
		}
	}
	u.setBusy("")
}

// save writes a changed config. Sharing online restarts when a setting it uses
// changed; the local HTTPS proxy reads its own settings as they change.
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

// reload is tsp reload: settings read again, dev servers looked for now.
func (u *ui) reload() {
	if _, err := core.ReloadLocalProxy(); err != nil {
		u.fail("Could not rescan", err.Error())
	}
	u.refreshSoon()
}

// restart is tsp restart, then says what serves now.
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
