package core

import "testing"

func TestShareAndLinkCommands_rejectBadInput(t *testing.T) {
	isolate(t)
	for name, code := range map[string]int{
		"share bogus":              cmdShare([]string{"bogus"}),
		"share tailscale on both":  cmdShare([]string{"tailscale", "on", "--tailnet", "--public"}),
		"share tailscale port":     cmdShare([]string{"tailscale", "on", "--https-port", "9999"}),
		"share cloudflare no zone": cmdShare([]string{"cloudflare", "on"}),
		"share cloudflare host":    cmdShare([]string{"cloudflare", "on", "--zone", "example.com", "--host", "a_b"}),
		"url no app":               cmdURL(nil),
		"open two apps":            cmdOpen([]string{"a", "b"}),
		"ls bad flag":              cmdLs([]string{"--nope"}),
	} {
		if code != 2 {
			t.Errorf("%s = %d, want 2", name, code)
		}
	}
	if code := cmdShare([]string{"-h"}); code != 0 {
		t.Errorf("share -h = %d, want 0", code)
	}
}
