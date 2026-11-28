package main

import (
	"strings"
	"testing"

	"github.com/meabed/dev-code-proxy/core"
)

func TestProblemRows_aProviderThatIsOnButNotOnlineComesFirstWithItsFix(t *testing.T) {
	u := &ui{}
	if rows := u.problemRows([]core.Provider{{Name: "tailscale", On: true, Online: true}, {Name: "cloudflare"}}, core.LocalState{}); rows != nil {
		t.Errorf("nothing to fix, yet %d rows", len(rows))
	}
	rows := u.problemRows([]core.Provider{
		{Name: "tailscale", On: true, Online: true},
		{Name: "cloudflare", On: true, Problem: "no Cloudflare credentials", Fix: "dcp cloudflare on --env-file .env"},
	}, core.LocalState{})
	if len(rows) != 4 || rows[0].kind != header || rows[1].label != "Cloudflare: no Cloudflare credentials" || !strings.HasPrefix(rows[2].label, "Fix: Copy") || rows[3].kind != separator {
		t.Errorf("rows = %+v", rows)
	}
}

func TestHelpRows_linkEveryGuide(t *testing.T) {
	help := (&ui{}).helpRows()
	if help.kind != submenu || len(help.sub) < 6 {
		t.Fatalf("help = %+v", help)
	}
	for _, r := range help.sub {
		if r.kind == item && !strings.HasPrefix(r.tip, "https://dev-code-proxy.com/") && !strings.Contains(r.label, "dcp doctor") {
			t.Errorf("%q points at %q", r.label, r.tip)
		}
	}
}
