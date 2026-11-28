package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meabed/tailscale-proxy/core"
)

// The app's own releases: the rolling desktop-latest release, named
// "Tailscale Proxy desktop <version>" (the CLI's releases are separate).
const latestAppRelease = "https://api.github.com/repos/meabed/dev-server-proxy/releases/tags/desktop-latest"

// appUpdate is this app against the newest desktop release.
type appUpdate struct {
	Current, Latest string
	Newer           bool
	Err             string
}

func fetchUpdate() appUpdate {
	u := appUpdate{Current: core.Version}
	c := http.Client{Timeout: 10 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, latestAppRelease, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.Do(req)
	if err != nil {
		u.Err = err.Error()
		return u
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		u.Err = "GitHub answered " + resp.Status
		return u
	}
	var rel struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		u.Err = err.Error()
		return u
	}
	fields := strings.Fields(rel.Name)
	if len(fields) == 0 {
		u.Err = fmt.Sprintf("the release %q names no version", rel.Name)
		return u
	}
	u.Latest = strings.TrimPrefix(fields[len(fields)-1], "v")
	u.Newer = newer(u.Latest, u.Current)
	return u
}

// newer reports whether version a is after b ("0.10.0" after "0.9.1"); a dev
// build is never behind.
func newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	if b == "dev" || len(pa) != 3 || len(pb) != 3 {
		return false
	}
	for i := range 3 {
		x, err1 := strconv.Atoi(pa[i])
		y, err2 := strconv.Atoi(pb[i])
		if err1 != nil || err2 != nil {
			return false
		}
		if x != y {
			return x > y
		}
	}
	return false
}
