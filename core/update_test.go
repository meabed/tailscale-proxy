package core

import (
	"testing"
)

func TestInstallMethod(t *testing.T) {
	cases := map[string]string{
		"/opt/homebrew/Cellar/dcp/0.1.0/bin/dcp":                                  "brew",
		"/opt/homebrew/Caskroom/dcp/0.1.0/dcp":                                    "brew",
		"/usr/local/Homebrew/bin/dcp":                                             "brew",
		"/Users/me/.npm/_npx/abc/node_modules/.bin/dcp":                           "npx",
		"/opt/homebrew/lib/node_modules/dev-code-proxy/bin/launcher.js":           "npm",
		"/Users/me/.cache/dev-code-proxy/v1.11.0/dcp":                             "npm",
		`C:\Users\me\AppData\Roaming\npm\node_modules\dev-code-proxy\bin\dcp.exe`: "npm",
		"/Users/me/proj/node_modules/dev-code-proxy-darwin-arm64/bin/dcp":         "npm",
		"/Users/me/bin/dcp":  "standalone",
		"/usr/local/bin/dcp": "standalone",
	}
	for path, want := range cases {
		if got := installMethod(path); got != want {
			t.Errorf("installMethod(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestNormalizeVer(t *testing.T) {
	if normalizeVer("v0.1.0") != normalizeVer("0.1.0") {
		t.Error("v-prefix should be ignored")
	}
	if normalizeVer(" 0.2.0 ") != "0.2.0" {
		t.Error("whitespace should be trimmed")
	}
}

func TestReleaseArchiveName(t *testing.T) {
	if got := releaseArchiveName("darwin", "arm64"); got != "dcp_darwin_arm64.tar.gz" {
		t.Errorf("got %q", got)
	}
	if got := releaseArchiveName("windows", "amd64"); got != "dcp_windows_amd64.zip" {
		t.Errorf("windows should be .zip, got %q", got)
	}
}
