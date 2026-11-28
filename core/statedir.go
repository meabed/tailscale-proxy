package core

import (
	"os"
	"path/filepath"
)

// Everything dcp keeps for a user lives in one folder, ~/.dcp: config.json, the
// local CA (ca/), the running names (routes/), the proxy's own copies of dcp
// (bin/), update.json, the logs (logs/), the admin sockets (run/) and the locks.

const stateDirName = ".dcp"

// stateDir is ~/.dcp.
func stateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, stateDirName), nil
}

// StateDir is stateDir for the desktop app.
func StateDir() (string, error) { return stateDir() }
