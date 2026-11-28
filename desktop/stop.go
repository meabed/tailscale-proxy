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

// checkLinks opens every link online from the outside, then says how each answered.
func (u *ui) checkLinks() {
	checks := core.CheckLinks()
	ok := 0
	var lines []string
	for _, c := range checks {
		if c.OK {
			ok++
		}
		lines = append(lines, c.Summary)
	}
	title := fmt.Sprintf("%d of %d links answer", ok, len(checks))
	if len(checks) == 0 {
		title, lines = "Nothing is online to check", []string{"The Sharing online rows say why."}
	}
	application.InvokeAsync(func() {
		d := u.app.Dialog.Info().SetTitle(title).SetMessage(strings.Join(lines, "\n"))
		d.AddButton("Copy").OnClick(func() { u.copy(strings.Join(lines, "\n")) })
		d.AddButton("OK").SetAsDefault()
		d.Show()
	})
}

// purgeCloudflare deletes the tunnel and its DNS records, after asking.
func (u *ui) purgeCloudflare() {
	application.InvokeAsync(func() {
		d := u.app.Dialog.Warning().SetTitle("Delete the tunnel and its DNS records?").
			SetMessage("tsp deletes the tunnel tsp-<this machine> and every DNS record that points at it in " + u.currentConfig().CloudflareZone + ". Turning Cloudflare sharing on again makes new ones.\n\nSame as: tsp share cloudflare off --purge")
		d.AddButton("Delete").SetAsDefault().OnClick(func() {
			go func() {
				n, err := core.PurgeCloudflare()
				if err != nil {
					u.fail("Could not delete the tunnel", err.Error())
					return
				}
				u.refreshSoon()
				application.InvokeAsync(func() {
					u.app.Dialog.Info().SetTitle("Deleted").SetMessage(fmt.Sprintf("The tunnel and %d DNS records are gone.", n)).Show()
				})
			}()
		})
		d.AddButton("Cancel").SetAsCancel()
		d.Show()
	})
}

// forgetCloudflare deletes the saved credentials, after asking.
func (u *ui) forgetCloudflare() {
	application.InvokeAsync(func() {
		d := u.app.Dialog.Warning().SetTitle("Forget the Cloudflare credentials?").
			SetMessage("tsp deletes the token or key it saved. To share through Cloudflare again: tsp share cloudflare on --env-file <file>.\n\nSame as: tsp share cloudflare off --forget")
		d.AddButton("Forget").SetAsDefault().OnClick(func() {
			if err := core.ForgetCloudflare(); err != nil {
				u.fail("Could not forget the credentials", err.Error())
			}
			u.refreshSoon()
		})
		d.AddButton("Cancel").SetAsCancel()
		d.Show()
	})
}
