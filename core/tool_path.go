package core

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

// The boot service and an app opened from the Finder get a bare PATH
// (/usr/bin:/bin:/usr/sbin:/sbin), without the folders where tailscale and
// docker live. toolPath finds them there too.

var toolDirs = map[string][]string{
	"darwin": {"/usr/local/bin", "/opt/homebrew/bin", "/Applications/Tailscale.app/Contents/MacOS", "/Applications/Docker.app/Contents/Resources/bin"},
	"linux":  {"/usr/local/bin", "/usr/bin", "/snap/bin"},
}

var toolCache sync.Map // name → resolved path

// toolPath is name's path: from PATH, else from the usual install folders for
// this OS, else name itself (exec then reports it missing).
func toolPath(name string) string {
	if p, ok := toolCache.Load(name); ok {
		return p.(string)
	}
	path := name
	if p, err := exec.LookPath(name); err == nil {
		path = p
	} else {
		for _, dir := range toolDirs[runtime.GOOS] {
			if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				path = p
				break
			}
		}
	}
	if path != name {
		toolCache.Store(name, path)
	}
	return path
}
