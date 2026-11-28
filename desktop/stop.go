package main

import (
	"fmt"
	"strings"

	"github.com/meabed/tailscale-proxy/core"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Stopping an app, the way `tsp stop` does: a native alert says what it ends
// and the command it runs, then Stop (SIGTERM, like Ctrl-C), Force Stop
// (SIGKILL to every process of it) or Copy Command. A stop that times out
// offers Force Stop.

const releasesURL = "https://github.com/meabed/tailscale-proxy/releases/tag/desktop-latest"

// confirmStop asks before stopping the app at a name or a port.
func (u *ui) confirmStop(target string) {
	plan, err := core.PlanStop(target, 0)
	if err != nil {
		u.fail("Can't stop "+target, err.Error())
		return
	}
	var msg strings.Builder
	if plan.Command != "" {
		fmt.Fprintf(&msg, "%s\n", plan.Command)
	}
	if plan.Stats != nil {
		fmt.Fprintf(&msg, "%s\n", statsText(plan.Stats))
	}
	fmt.Fprintf(&msg, "\nStop asks it to exit, like Ctrl-C:\n%s\n\nForce Stop ends %s at once:\n%s", plan.Graceful, plural(plan.Procs, "process"), plan.Force)
	application.InvokeAsync(func() {
		d := u.app.Dialog.Warning().SetTitle("Stop " + plan.What + "?").SetMessage(msg.String())
		d.AddButton("Stop").SetAsDefault().OnClick(func() { go u.runStop(plan, false) })
		d.AddButton("Force Stop").OnClick(func() { go u.runStop(plan, true) })
		d.AddButton("Copy Command").OnClick(func() { u.copy(plan.Graceful) })
		d.AddButton("Cancel").SetAsCancel()
		d.Show()
	})
}

func (u *ui) runStop(plan core.StopPlan, force bool) {
	res := plan.Run(force)
	u.refreshSoon()
	if res.Stopped {
		return // the menu shows it gone
	}
	application.InvokeAsync(func() {
		d := u.app.Dialog.Warning().SetTitle(plan.What + " is still running").SetMessage(res.Error)
		if !force {
			d.SetMessage(res.Error + "\n\nIt may be finishing work, or it ignores SIGTERM. Force Stop ends it at once:\n" + plan.Force)
			d.AddButton("Force Stop").SetAsDefault().OnClick(func() { go u.runStop(plan, true) })
		}
		d.AddButton("OK").SetAsCancel()
		d.Show()
	})
}

func (u *ui) checkUpdate() {
	info := fetchUpdate()
	u.mu.Lock()
	u.update = info
	u.mu.Unlock()
	u.refreshSoon()
	switch {
	case info.Err != "":
		u.fail("Could not check for updates", info.Err)
	case info.Newer:
		u.showUpdate()
	default:
		application.InvokeAsync(func() {
			u.app.Dialog.Info().SetTitle("You're up to date").SetMessage(appName + " " + info.Current + " is the latest release.").Show()
		})
	}
}

func (u *ui) showUpdate() {
	u.mu.Lock()
	info := u.update
	u.mu.Unlock()
	application.InvokeAsync(func() {
		d := u.app.Dialog.Info().SetTitle(appName + " " + info.Latest + " is out").
			SetMessage("You have " + info.Current + ". Download the new app from its release page, then replace this one.\n\nThe tsp command and the local HTTPS proxy update separately (brew upgrade, npm i -g tailscale-proxy; the proxy installs releases itself).")
		d.AddButton("Open Releases").SetAsDefault().OnClick(func() { u.open(releasesURL) })
		d.AddButton("Later").SetAsCancel()
		d.Show()
	})
}

func (u *ui) about() {
	u.mu.Lock()
	local := u.local.Proxy
	u.mu.Unlock()
	proxy := "not running (tsp service install sets it up)"
	if local.Running {
		proxy = "tsp " + local.Version + ", running"
	}
	application.InvokeAsync(func() {
		d := u.app.Dialog.Info().SetTitle(appName + " " + core.Version).
			SetMessage("Shares your dev servers online through Tailscale, and lists the https://*.localhost apps of this computer.\n\nLocal HTTPS proxy: " + proxy)
		d.AddButton("Documentation").OnClick(func() { u.open(docsURL) })
		d.AddButton("OK").SetAsDefault()
		d.Show()
	})
}

// offerSharing explains a link that is not online yet, and offers to turn its
// provider on.
func (u *ui) offerSharing(provider, link string) {
	application.InvokeAsync(func() {
		d := u.app.Dialog.Question().SetTitle("Not online yet").
			SetMessage(link + " is this app's " + provider + " address once " + provider + " sharing is online. Until then it opens nothing.\n\nThe menu's " + provider + " row says why it is not online, with the fix.")
		if provider == "tailscale" || u.currentConfig().CloudflareZone != "" {
			d.AddButton("Turn " + provider + " Sharing On").SetAsDefault().OnClick(func() { go u.setProvider(provider, true) })
		}
		d.AddButton("Copy Link").OnClick(func() { u.copy(link) })
		d.AddButton("Cancel").SetAsCancel()
		d.Show()
	})
}
