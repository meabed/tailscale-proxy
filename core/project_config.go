package core

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A project can say how dcp serves it, in the file its ecosystem already has.
// The first of these in the project root wins:
//
//	.dcp.json                    { "name": "api.acme" }            any language
//	package.json                 "dcp": { … }
//	deno.json / deno.jsonc       "dcp": { … }
//	pyproject.toml               [tool.dcp]
//	Cargo.toml                   [package.metadata.dcp]
//	composer.json                "extra": { "dcp": { … } }
//
// One resolver serves the local names (the proxy's watcher), sharing online, `dcp
// start` and `dcp run`.

// projectConfig is a project's dcp settings; every field is optional.
type projectConfig struct {
	Name    string // https://<name>.localhost (default: the folder's slug)
	Share   string // "" (the user's mode), "off", "private", "public": how `dcp start` exposes it
	Path    string // the Tailscale path segment (default: the name's first label, or the slug)
	Port    int    // the app's listener when the project runs several
	Enabled bool   // false: dcp leaves the project alone
	Script  string // dcp run: a package.json script, or (other files) a shell command
	Open    string // the page every link of the app opens, e.g. /dev/index.html (default: /)
	File    string // where it came from, "" when the project has none
}

// projectConfigFiles in the order they are tried.
var projectConfigFiles = []string{".dcp.json", "package.json", "deno.json", "deno.jsonc", "pyproject.toml", "Cargo.toml", "composer.json"}

// rawProjectConfig is the "dcp" object as written; share is false or a string.
type rawProjectConfig struct {
	Name    string          `json:"name"`
	Share   json.RawMessage `json:"share"`
	Path    string          `json:"path"`
	Port    int             `json:"port"`
	Enabled *bool           `json:"enabled"`
	Script  string          `json:"script"`
	Open    string          `json:"open"`
}

type configCacheEntry struct {
	mod  time.Time
	size int64
	cfg  projectConfig
	ok   bool // the file has a dcp section
	err  error
}

var configCache sync.Map // path → configCacheEntry

// loadProjectConfig returns root's dcp settings (defaults when it has none). An
// error names the file, what is wrong with it and the fix; every caller then
// leaves the project alone. It fails closed: a config file dcp may not trust
// (owned by someone else, writable by others, a link out of the project) is an
// error, never skipped for a later file or the defaults, which could expose a
// project its own config keeps private. Only a file that is not there lets the
// next one, or the defaults, apply.
func loadProjectConfig(root string) (projectConfig, error) {
	if root == "" {
		return projectConfig{Enabled: true}, nil
	}
	for _, name := range projectConfigFiles {
		path := filepath.Join(root, name)
		fi, why := trustedConfigFile(root, path)
		if why != "" {
			return projectConfig{}, fmt.Errorf("%s: not read, %s; dcp leaves this project alone until it is fixed", path, why)
		}
		if fi == nil {
			continue
		}
		var e configCacheEntry
		if v, ok := configCache.Load(path); ok && v.(configCacheEntry).mod.Equal(fi.ModTime()) && v.(configCacheEntry).size == fi.Size() {
			e = v.(configCacheEntry)
		} else {
			e = configCacheEntry{mod: fi.ModTime(), size: fi.Size()}
			e.cfg, e.ok, e.err = parseProjectConfigFile(path)
			configCache.Store(path, e)
		}
		if e.err != nil {
			return projectConfig{}, e.err
		}
		if e.ok {
			return e.cfg, nil
		}
	}
	return projectConfig{Enabled: true}, nil
}

// trustedConfigFile returns path's info when dcp may read it: a regular file this
// user owns that no one else can write, in a folder no one else can write; a link
// is followed only to a file inside the project. nil and why when it is not; nil
// and "" when there is no such file.
func trustedConfigFile(root, path string) (os.FileInfo, string) {
	li, err := os.Lstat(path)
	if err != nil {
		return nil, ""
	}
	if li.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(path)
		realRoot, rerr := filepath.EvalSymlinks(root)
		if err != nil || rerr != nil {
			return nil, "a link dcp cannot follow"
		}
		if rel, err := filepath.Rel(realRoot, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, "a link to a file outside the project"
		}
	}
	fi, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, ""
	case fi.IsDir():
		return nil, ""
	case !ownedByMe(fi):
		return nil, "it belongs to another user: chown $(id -un) " + path
	case othersCanWrite(fi):
		return nil, fmt.Sprintf("others can change it (mode %v): chmod go-w %s", fi.Mode().Perm(), path)
	}
	if di, err := os.Stat(root); err != nil || worldWritable(di) {
		return nil, "its folder is writable by anyone: chmod o-w " + root
	}
	return fi, ""
}

// parseProjectConfigFile reads the dcp section of one file (ok=false: it has none).
func parseProjectConfigFile(path string) (projectConfig, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return projectConfig{}, false, err
	}
	var raw *rawProjectConfig
	switch base := filepath.Base(path); base {
	case ".dcp.json":
		raw = &rawProjectConfig{}
		err = json.Unmarshal(data, raw)
	case "package.json", "deno.json", "deno.jsonc":
		var doc struct {
			DCP *rawProjectConfig `json:"dcp"`
		}
		if base == "deno.jsonc" {
			data = stripJSONC(data)
		}
		err = json.Unmarshal(data, &doc)
		raw = doc.DCP
	case "composer.json":
		var doc struct {
			Extra struct {
				DCP *rawProjectConfig `json:"dcp"`
			} `json:"extra"`
		}
		err = json.Unmarshal(data, &doc)
		raw = doc.Extra.DCP
	case "pyproject.toml":
		raw, err = tomlTable(data, "tool.dcp")
	case "Cargo.toml":
		raw, err = tomlTable(data, "package.metadata.dcp")
	}
	if err != nil {
		return projectConfig{}, false, fmt.Errorf("%s: %v", path, err)
	}
	if raw == nil {
		return projectConfig{}, false, nil
	}
	cfg, err := raw.validate()
	if err != nil {
		return projectConfig{}, false, fmt.Errorf("%s: %v", path, err)
	}
	cfg.File = path
	return cfg, true, nil
}

func (r *rawProjectConfig) validate() (projectConfig, error) {
	cfg := projectConfig{Name: r.Name, Path: r.Path, Port: r.Port, Enabled: r.Enabled == nil || *r.Enabled, Script: r.Script, Open: r.Open}
	if cfg.Name != "" {
		if err := validateName(cfg.Name); err != nil {
			return cfg, err
		}
	}
	if cfg.Path != "" && slugify(cfg.Path) != cfg.Path {
		return cfg, fmt.Errorf("path %q: use lowercase letters, digits and dashes (e.g. %q)", cfg.Path, slugify(cfg.Path))
	}
	if cfg.Open != "" && (!openPage.MatchString(cfg.Open) || strings.HasPrefix(cfg.Open, "//")) {
		return cfg, fmt.Errorf("open %q: a path on the app, starting with / (e.g. \"/dev/index.html\")", cfg.Open)
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return cfg, fmt.Errorf("port %d is not a TCP port", cfg.Port)
	}
	switch share := strings.TrimSpace(string(r.Share)); share {
	case "", "null", "true":
	case "false":
		cfg.Share = "off"
	case `"private"`, `"public"`:
		cfg.Share = strings.Trim(share, `"`)
	default:
		return cfg, fmt.Errorf(`share %s: use false, "private" or "public"`, share)
	}
	return cfg, nil
}

// pathSlug is the project's Tailscale path segment: path, else the name's first
// label, else the folder slug.
func (c projectConfig) pathSlug(folderSlug string) string {
	switch {
	case c.Path != "":
		return c.Path
	case c.Name != "":
		first, _, _ := strings.Cut(c.Name, ".")
		return first
	}
	return folderSlug
}

// stripJSONC drops // and /* */ comments and trailing commas outside strings.
func stripJSONC(in []byte) []byte {
	var out bytes.Buffer
	inStr, esc := false, false
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case inStr:
			out.WriteByte(c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(in) && in[i+1] == '/':
			for i < len(in) && in[i] != '\n' {
				i++
			}
			out.WriteByte('\n')
		case c == '/' && i+1 < len(in) && in[i+1] == '*':
			end := bytes.Index(in[i+2:], []byte("*/"))
			if end < 0 {
				return out.Bytes()
			}
			i += end + 3
		case c == ',':
			j := i + 1
			for j < len(in) && strings.ContainsRune(" \t\r\n", rune(in[j])) {
				j++
			}
			if j < len(in) && (in[j] == '}' || in[j] == ']') {
				continue // a trailing comma
			}
			out.WriteByte(c)
		default:
			out.WriteByte(c)
		}
	}
	return out.Bytes()
}

// tomlTable reads the keys of one [table] of a TOML file: strings (basic and
// literal), booleans and integers, which is all a dcp table holds. nil: the file
// has no such table.
func tomlTable(data []byte, table string) (*rawProjectConfig, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	in, found := false, false
	fields := map[string]json.RawMessage{}
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			header := strings.TrimSpace(strings.Trim(stripTOMLComment(line), "[] \t"))
			in = header == table
			found = found || in
			continue
		}
		if !in {
			continue
		}
		key, value, ok := strings.Cut(stripTOMLComment(line), "=")
		if !ok {
			return nil, fmt.Errorf("line %d: want key = value", n)
		}
		key = strings.Trim(strings.TrimSpace(key), `"`)
		v, err := tomlValue(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("line %d (%s): %v", n, key, err)
		}
		fields[key] = v
	}
	if !found {
		return nil, nil
	}
	doc, _ := json.Marshal(fields)
	var raw rawProjectConfig
	if err := json.Unmarshal(doc, &raw); err != nil {
		return nil, err
	}
	return &raw, nil
}

// tomlValue turns a TOML scalar into JSON.
func tomlValue(v string) (json.RawMessage, error) {
	switch {
	case v == "true" || v == "false":
		return json.RawMessage(v), nil
	case strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) && len(v) >= 2:
		s, err := strconv.Unquote(v)
		if err != nil {
			return nil, errors.New("bad string")
		}
		return json.Marshal(s)
	case strings.HasPrefix(v, "'") && strings.HasSuffix(v, "'") && len(v) >= 2:
		return json.Marshal(v[1 : len(v)-1])
	}
	if n, err := strconv.Atoi(strings.ReplaceAll(v, "_", "")); err == nil {
		return json.Marshal(n)
	}
	return nil, fmt.Errorf("unsupported value %s (use a string, true/false or a number)", v)
}

// stripTOMLComment cuts a # comment that is not inside a string.
func stripTOMLComment(line string) string {
	inStr := byte(0)
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case inStr != 0:
			if c == '\\' && inStr == '"' {
				i++
			} else if c == inStr {
				inStr = 0
			}
		case c == '"' || c == '\'':
			inStr = c
		case c == '#':
			return strings.TrimSpace(line[:i])
		}
	}
	return line
}

// openPage is what "open" may be: a path on the app, with an optional query,
// in URL-safe characters only (it ends up in links, and in the command that opens
// a browser).
var openPage = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*(\?[A-Za-z0-9._~=%-]*)?$`)

// openedURL is url (an app's link, any provider) at the page the project in dir
// says to open ("open": "/dev/index.html"), or url as it is.
func openedURL(url, dir string) string {
	if dir == "" || url == "" {
		return url
	}
	cfg, err := loadProjectConfig(dir)
	if err != nil || cfg.Open == "" {
		return url
	}
	return strings.TrimSuffix(url, "/") + cfg.Open
}

// opened is the set with each link at the project's open page.
func (s appLinkSet) opened(dir string) appLinkSet {
	at := func(l *onlineLink) *onlineLink {
		if l == nil {
			return nil
		}
		c := *l
		c.URL = openedURL(c.URL, dir)
		return &c
	}
	return appLinkSet{Tailscale: at(s.Tailscale), Cloudflare: at(s.Cloudflare)}
}
