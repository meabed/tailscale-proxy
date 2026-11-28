package core

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// `dcp uninstall` takes back everything dcp set up on this machine, safe to run
// again: the Serve/Funnel entry pointing at dcp, the boot service, the local CA's
// trust, and ~/.dcp. The CLI itself is removed the way it was
// installed (brew, npm), which it prints; a standalone binary goes with --all.

func uninstallUsage() {
	fmt.Print(`dcp uninstall — remove everything dcp set up on this machine

Usage:
  dcp uninstall [--yes] [--all]

Removes, each only if present:
  the Tailscale Serve/Funnel entry that points at dcp
  the boot service (the local HTTPS proxy; sudo asks for your password)
  the local CA from the OS trust store (macOS: a dialog at the Mac's screen)
  ~/.dcp: the CA, running names, the proxy's copy of dcp
Then prints how to remove the dcp command itself (brew uninstall, npm rm).

Flags:
  --yes   don't ask first (needed without a terminal)
  --all   also config.json, and a standalone dcp binary itself

Examples:
  dcp uninstall           # asks, then removes; run it again any time, it is safe
  dcp uninstall --yes --all
`)
}

// uninstallStep prints one line: ✓ done, – nothing to do, ✗ failed (with the next step).
func uninstallStep(ok bool, skipped bool, line, next string) bool {
	switch {
	case skipped:
		fmt.Println("– " + line)
	case ok:
		fmt.Println("✓ " + line)
	default:
		fmt.Println("✗ " + line)
		if next != "" {
			fmt.Println("    → " + next)
		}
	}
	return ok || skipped
}

func cmdUninstall(argv []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.Usage = uninstallUsage
	yes := fs.Bool("yes", false, "don't ask first")
	all := fs.Bool("all", false, "also config.json and a standalone binary")
	if code, stop := parseFlags(fs, argv); stop {
		return code
	}
	if fs.NArg() > 0 {
		uninstallUsage()
		return 2
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !*yes {
		if !stdinIsTerminal() {
			fmt.Fprintln(os.Stderr, "dcp uninstall: add --yes to remove without asking (no terminal to ask in)")
			return 2
		}
		fmt.Print("Remove dcp's boot service, its CA from the trust store, and ~/.dcp? [y/N] ")
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("Nothing removed.")
			return 1
		}
	}
	ok := true
	ok = uninstallExposure() && ok
	ok = uninstallService() && ok
	ok = uninstallTrust(dir) && ok
	ok = uninstallState(dir, *all) && ok
	uninstallBinary(*all)
	if !ok {
		fmt.Println("\nSome steps failed: fix the ✗ lines, then run dcp uninstall again (it skips what is gone).")
		return 1
	}
	return 0
}

// uninstallExposure removes the Serve/Funnel entry when it points at dcp's local
// proxy port; anyone else's entry stays.
func uninstallExposure() bool {
	if _, err := lookPath("tailscale"); err != nil {
		return uninstallStep(true, true, "Tailscale Serve/Funnel: tailscale is not installed", "")
	}
	cfg, _, _, _ := LoadConfig()
	target := "127.0.0.1:" + strconv.Itoa(cfg.Port)
	out, _, err := serviceRunner.Run("tailscale", "serve", "status")
	if err != nil || !strings.Contains(out, target) {
		return uninstallStep(true, true, "Tailscale Serve/Funnel: no entry points at dcp", "")
	}
	for _, m := range []Mode{ModeFunnel, ModeServe} {
		if err := exposeReset(serviceRunner, m); err != nil {
			return uninstallStep(false, false, "Tailscale Serve/Funnel entry: "+err.Error(), "tailscale serve reset")
		}
	}
	return uninstallStep(true, false, "Tailscale Serve/Funnel entry removed (it pointed at "+target+")", "")
}

// uninstallService removes the boot service through `dcp service uninstall` (sudo).
func uninstallService() bool {
	s, supported := servicePlatform()
	if !supported || !s.installed() {
		return uninstallStep(true, true, "boot service: not installed", "")
	}
	code, done := elevate([]string{"uninstall"}, "removing the boot service")
	if !done {
		if err := s.uninstall(serviceRunner); err != nil {
			return uninstallStep(false, false, "boot service: "+err.Error(), "sudo dcp service uninstall")
		}
		code = 0
	}
	return uninstallStep(code == 0, false, "boot service removed: nothing answers https://*.localhost now", "sudo dcp service uninstall")
}

// untrustCommands returns the commands that take the CA out of the OS trust store
// on goos, by its name (it may be from an earlier CA that is gone from disk).
func untrustCommands(goos, caPath, home string, root bool) [][]string {
	switch goos {
	case "darwin":
		keychain := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
		var cmds [][]string
		if caPath != "" {
			cmds = append(cmds, []string{"security", "remove-trusted-cert", caPath})
		}
		return append(cmds, []string{"security", "delete-certificate", "-c", "dev-code-proxy local CA", keychain})
	case "windows":
		return [][]string{{"certutil", "-user", "-delstore", "Root", "dev-code-proxy local CA"}}
	}
	cmds := [][]string{
		{"rm", "-f", "/usr/local/share/ca-certificates/dev-code-proxy-ca.crt", "/etc/pki/ca-trust/source/anchors/dev-code-proxy-ca.pem"},
	}
	if _, err := lookPath("update-ca-certificates"); err == nil {
		cmds = append(cmds, []string{"update-ca-certificates", "--fresh"})
	} else if _, err := lookPath("update-ca-trust"); err == nil {
		cmds = append(cmds, []string{"update-ca-trust"})
	}
	if !root {
		for i, c := range cmds {
			cmds[i] = append([]string{"sudo"}, c...)
		}
	}
	return cmds
}

// uninstallTrust takes the CA out of the trust store when it is trusted.
func uninstallTrust(dir string) bool {
	ca, err := loadCA(caFiles(dir))
	if err != nil || !caTrusted(ca) {
		return uninstallStep(true, true, "local CA: not in the OS trust store", "")
	}
	if runtime.GOOS == "darwin" && os.Getenv("SSH_CONNECTION") != "" {
		return uninstallStep(false, false, "local CA still trusted: macOS asks for that in a dialog at the Mac's screen",
			"run `dcp uninstall` in a terminal there, or remove \"dev-code-proxy local CA\" in Keychain Access")
	}
	home, _ := os.UserHomeDir()
	for _, c := range untrustCommands(runtime.GOOS, ca.certPEM, home, geteuid() == 0) {
		if err := interactive(c); err != nil && c[len(c)-1] != "update-ca-trust" {
			return uninstallStep(false, false, "local CA: "+strings.Join(c, " ")+": "+err.Error(),
				`remove "dev-code-proxy local CA" from the trust store by hand (Keychain Access on macOS)`)
		}
	}
	return uninstallStep(true, false, "local CA removed from the OS trust store", "")
}

// uninstallState deletes ~/.dcp, keeping config.json unless all.
func uninstallState(dir string, all bool) bool {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return uninstallStep(true, true, dir+": already gone", "")
	}
	if err != nil {
		return uninstallStep(false, false, dir+": "+err.Error(), "rm -rf "+dir)
	}
	kept := false
	for _, e := range entries {
		if e.Name() == "config.json" && !all {
			kept = true
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return uninstallStep(false, false, dir+": "+err.Error(), "rm -rf "+dir)
		}
	}
	if kept {
		return uninstallStep(true, false, dir+" emptied (config.json kept: --all removes it)", "")
	}
	_ = os.Remove(dir)
	return uninstallStep(true, false, dir+" removed", "")
}

// uninstallBinary removes a standalone dcp with --all, and otherwise says how the
// dcp command goes, the way it was installed.
func uninstallBinary(all bool) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	switch installMethod(exe) {
	case "brew":
		fmt.Println("\nLast step, the dcp command: brew uninstall dcp")
	case "npm":
		fmt.Println("\nLast step, the dcp command: npm rm -g dev-code-proxy")
	case "npx":
		fmt.Println("\nNothing else: npx keeps no dcp installed.")
	default:
		if !all {
			fmt.Println("\nLast step, the dcp command: rm " + exe + "   (or dcp uninstall --all)")
			return
		}
		if err := os.Remove(exe); err != nil {
			uninstallStep(false, false, "dcp binary "+exe+": "+err.Error(), "rm "+exe)
			return
		}
		uninstallStep(true, false, "dcp binary "+exe+" removed", "")
	}
}
