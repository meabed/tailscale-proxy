package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/meabed/tailscale-proxy/core"
)

// prefs are the app's own settings, apart from the shared config.json:
// ~/.tsp/desktop.json.
type prefs struct {
	ShareAtLaunch bool `json:"shareAtLaunch"` // start sharing online when the app opens, as `tsp` does
}

func prefsPath() (string, error) {
	dir, err := core.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "desktop.json"), nil
}

func loadPrefs() prefs {
	p := prefs{ShareAtLaunch: true}
	if path, err := prefsPath(); err == nil {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	return p
}

func savePrefs(p prefs) error {
	path, err := prefsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
