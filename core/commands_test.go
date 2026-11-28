package core

import "testing"

func TestShareAndLinkCommands_rejectBadInput(t *testing.T) {
	isolate(t)
	for name, code := range map[string]int{
		"tailscale bogus":    cmdTailscale([]string{"bogus"}),
		"tailscale on both":  cmdTailscale([]string{"on", "--tailnet", "--public"}),
		"tailscale port":     cmdTailscale([]string{"on", "--https-port", "9999"}),
		"cloudflare no zone": cmdCloudflare([]string{"on"}),
		"cloudflare host":    cmdCloudflare([]string{"on", "--zone", "example.com", "--host", "a_b"}),
		"status bogus":       cmdStatus([]string{"--bogus"}),
		"url no app":         cmdURL(nil),
		"open two apps":      cmdOpen([]string{"a", "b"}),
		"ls bad flag":        cmdLs([]string{"--nope"}),
	} {
		if code != 2 {
			t.Errorf("%s = %d, want 2", name, code)
		}
	}
	for _, cmd := range []func([]string) int{cmdTailscale, cmdCloudflare, cmdStatus} {
		if code := cmd([]string{"-h"}); code != 0 {
			t.Errorf("-h = %d, want 0", code)
		}
	}
}
