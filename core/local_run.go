package core

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// `dcp run` starts an app on a free port and serves it at https://<name>.localhost
// while it runs:
//
//	dcp run                                       # package.json "dcp": {"name": "api.acme", "script": "dev:app"}
//	dcp run api.acme -- node server.js            # an app that reads PORT itself
//	dcp run web -- 'vite --port $PORT --host $HOST'   # one quoted command: run by the shell, so $PORT expands
//	DCP=0 dcp run                                 # run the script as is: no port, no name
//
// The app gets PORT, HOST=127.0.0.1 and (unless set) NODE_EXTRA_CA_CERTS.

func runUsage() {
	fmt.Print(`dcp run — run an app at https://<name>.localhost, on any stack, with PORT and HOST set

A dev server needs no dcp run: the local proxy finds it and serves it by itself (dcp ls).
dcp run is for an app that should get its port from dcp.

Usage:
  dcp run [--force]                       name and script from the project's config:
                                          package.json "dcp" {name, script: a package.json script},
                                          or .dcp.json (and the others) {name, script: a shell command}
  dcp run [--force] <name> -- <cmd...>    a command that reads $PORT itself
  dcp run [--force] <name> -- '<command>' one quoted command, run by the shell:
                                          $PORT and $HOST expand when it runs

The app gets PORT (stable per name, 4000-4999), HOST=127.0.0.1 and
NODE_EXTRA_CA_CERTS (the local CA). Its server must listen on $PORT and $HOST.

package.json (npm, pnpm, yarn, bun):
  "scripts": { "dev": "dcp run", "dev:app": "vite --port $PORT --host $HOST" },
  "dcp": { "name": "web.acme", "script": "dev:app" }
  then: npm run dev        DCP=0 npm run dev runs dev:app unchanged (its own port)

.dcp.json (any language):
  { "name": "api.acme", "script": "uvicorn main:app --reload --port $PORT --host $HOST" }
  then: dcp run

Examples:
` + examplesText("api") + `
  Running names: dcp ls, or https://dcp.localhost (the dashboard).

Flags:
  --force   take the name over from another running "dcp run"
`)
}

// runSpec is what to start, resolved from the arguments or package.json.
type runSpec struct {
	name string
	argv []string
}

// packageJSON is the part of package.json `dcp run` reads besides "dcp".
type packageJSON struct {
	Scripts map[string]string `json:"scripts"`
}

// resolveRun turns the arguments, or the project's dcp config (loadProjectConfig:
// .dcp.json, package.json, …), into a name and command. A package.json script runs
// with the package manager that invoked `dcp run` (npm_execpath); a script in any
// other file is a shell command.
func resolveRun(args []string, dir string, getenv func(string) string) (runSpec, error) {
	if len(args) > 0 {
		if len(args) > 1 && args[1] == "--" {
			args = append(args[:1], args[2:]...)
		}
		if len(args) < 2 {
			return runSpec{}, errors.New("give a command after the name: dcp run <name> -- <cmd...> (or one quoted command: dcp run <name> -- 'vite --port $PORT')")
		}
		return runSpec{name: args[0], argv: commandArgv(args[1:])}, validateName(args[0])
	}
	root := projectRootDir(dir)
	cfg, err := loadProjectConfig(root)
	if err != nil {
		return runSpec{}, err
	}
	if cfg.File == "" || cfg.Name == "" || cfg.Script == "" {
		return runSpec{}, errors.New(`name the app and its dev command in .dcp.json ({"name": "api", "script": "<command using $PORT>"}) or package.json ("dcp": {"name", "script"}), or run: dcp run <name> -- '<command>'`)
	}
	if filepath.Base(cfg.File) != "package.json" {
		return runSpec{name: cfg.Name, argv: shellArgv(cfg.Script)}, nil // a shell command, run where the project is
	}
	data, err := os.ReadFile(cfg.File)
	if err != nil {
		return runSpec{}, err
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return runSpec{}, fmt.Errorf("reading package.json: %v", err)
	}
	if _, ok := pkg.Scripts[cfg.Script]; !ok {
		return runSpec{}, fmt.Errorf("package.json has no script %q (named in \"dcp\".script)", cfg.Script)
	}
	pm := getenv("npm_execpath")
	if pm == "" {
		pm = "npm"
	}
	return runSpec{name: cfg.Name, argv: []string{pm, "run", cfg.Script}}, nil
}

// commandArgv is the process to start for the words after the name. One word
// with spaces in it is a shell command (`dcp run web -- 'vite --port $PORT'`):
// the platform shell runs it, so $PORT and $HOST expand when it runs, in the
// app's environment, not in the caller's shell before dcp sets them. Several
// words run as they are (an app that reads PORT itself).
func commandArgv(words []string) []string {
	if len(words) != 1 || !strings.ContainsAny(words[0], " \t\n") {
		return words
	}
	return shellArgv(words[0])
}

// shellBuiltins start scripts `exec` cannot run (a builtin or a keyword).
var shellBuiltins = map[string]bool{
	"exit": true, "cd": true, "export": true, "set": true, "unset": true, "source": true, ".": true, "alias": true,
	"eval": true, "exec": true, "trap": true, "wait": true, "read": true, "shift": true, "return": true, "local": true,
	"if": true, "for": true, "while": true, "until": true, "case": true, "function": true, "{": true, "!": true, "[[": true,
}

// execScript prefixes a simple command with exec, so the shell becomes the app:
// signals reach it directly and its exit code is dcp's. A script with control
// operators, redirections, an assignment or a builtin first runs as written.
func execScript(script string) string {
	trimmed := strings.TrimSpace(script)
	first, _, _ := strings.Cut(trimmed, " ")
	if strings.ContainsAny(trimmed, ";&|<>()`\n{}") || strings.Contains(trimmed, "$(") ||
		strings.Contains(first, "=") || shellBuiltins[first] {
		return script
	}
	return "exec " + trimmed
}

// runEnv is the app's environment: the caller's plus the port, the loopback
// host, and the local CA for Node/Bun clients calling other *.localhost names.
func runEnv(base []string, port int, caPath string, getenv func(string) string) []string {
	env := append(append([]string(nil), base...), "PORT="+strconv.Itoa(port), "HOST=127.0.0.1")
	if caPath != "" && getenv("NODE_EXTRA_CA_CERTS") == "" {
		env = append(env, "NODE_EXTRA_CA_CERTS="+caPath)
	}
	return env
}

// splitRunArgs separates `[flags] [<name>] [-- <cmd...>]`: everything after the
// first "--" is the command, untouched; flags must come before the name.
func splitRunArgs(argv []string) (flags, rest []string) {
	for i, a := range argv {
		if a == "--" {
			return argv[:i], append([]string{"--"}, argv[i+1:]...)
		}
	}
	return argv, nil
}

func cmdRun(argv []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.Usage = runUsage
	force := fs.Bool("force", false, "take the name over")
	flags, cmd := splitRunArgs(argv)
	if err := fs.Parse(flags); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	args := fs.Args()
	if len(args) > 1 || (len(args) == 1 && cmd == nil) {
		// `dcp run api bun x` / `dcp run api --force -- x`: anything after the name needs the "--".
		fmt.Fprintf(os.Stderr, "dcp run: put flags before the name and the command after --: dcp run [--force] <name> -- <cmd...> (got %q)\n", strings.Join(argv, " "))
		return 2
	}
	if len(cmd) > 0 && len(args) == 0 {
		fmt.Fprintln(os.Stderr, "dcp run: name the app before --: dcp run <name> -- <cmd...>")
		return 2
	}
	cwd, _ := os.Getwd()
	spec, err := resolveRun(append(args, cmd...), cwd, os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dcp run:", err)
		return 2
	}
	if os.Getenv("DCP") == "0" {
		return runChild(spec.argv, os.Environ())
	}
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dcp run:", err)
		return 1
	}
	reg := newLocalRegistry(filepath.Join(dir, "routes"))
	release, ok, err := reg.claim(spec.name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dcp run:", err)
		return 1
	}
	if !ok {
		prev, _ := reg.read(spec.name)
		if !*force {
			fmt.Fprintf(os.Stderr, "dcp run: %s already runs (pid %d, %s, port %d). Stop it, or take it over with: dcp run --force\n", localRoute{Name: spec.name}.URL(), prev.PID, prev.Dir, prev.Port)
			return 1
		}
		if release, ok = takeOver(reg, spec.name, prev); !ok {
			fmt.Fprintf(os.Stderr, "dcp run: pid %d did not give %s up within 5s\n", prev.PID, spec.name)
			return 1
		}
	}
	defer release()
	defer reg.remove(spec.name) // before the claim is released (defers run last-in first-out)

	taken := map[int]bool{}
	for _, rt := range reg.list() {
		taken[rt.Port] = true
	}
	port, err := pickPort(spec.name, taken, portFree)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dcp run:", err)
		return 1
	}
	rt := localRoute{Name: spec.name, Port: port, PID: os.Getpid(), Dir: cwd}
	if err := reg.add(rt); err != nil {
		fmt.Fprintln(os.Stderr, "dcp run:", err)
		return 1
	}
	caPath := ""
	if ca, err := ensureCA(dir); err == nil {
		caPath = ca.certPEM
	}
	fmt.Fprintf(os.Stderr, "dcp: %s → 127.0.0.1:%d (PORT=%d HOST=127.0.0.1)%s\n", rt.URL(), port, port, boardNote("; all names: %s"))
	healProxy(dir, rt)
	return runChild(spec.argv, runEnv(os.Environ(), port, caPath, os.Getenv))
}

// healProxy makes sure the local HTTPS proxy runs this dcp version. In a
// terminal it sets it up (dcp service install: sudo only when the boot service
// must change); elsewhere (CI, a pipe) it only says what to run.
func healProxy(dir string, rt localRoute) {
	st, ok := runningProxy(dir)
	if ok && !st.outdated() {
		return
	}
	s, supported := servicePlatform()
	// A development build never installs the machine's boot service by itself (run
	// `dcp service install` with it on purpose instead).
	if supported && stdinIsTerminal() && Version != "dev" {
		self, err := os.Executable()
		if err == nil {
			self, err = filepath.EvalSymlinks(self)
		}
		if err == nil && setupLocalHTTPS(s, self) == 0 {
			return
		}
	}
	if !ok {
		fmt.Fprintf(os.Stderr, "dcp: ⚠ the local HTTPS proxy is not running, so %s will not answer: dcp service install\n", rt.URL())
		return
	}
	fmt.Fprintf(os.Stderr, "dcp: the local proxy runs dcp %s (this is %s): dcp service install updates it\n", st.Version, Version)
}

// stdinIsTerminal is replaced in tests.
var stdinIsTerminal = func() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// takeOver asks the run that holds name (prev) to stop, then claims the name as
// soon as its lock is free (up to 5s). The pid comes from the holder's own route
// file and the holder still has the lock, so the signal reaches that run.
func takeOver(reg *localRegistry, name string, prev localRoute) (release func(), ok bool) {
	fmt.Fprintf(os.Stderr, "dcp: taking %s over from pid %d\n", localRoute{Name: name}.URL(), prev.PID)
	if prev.PID > 0 {
		_ = stopProcess(prev.PID)
	}
	release, ok, err := waitLock(reg.lock(name), 5*time.Second)
	return release, err == nil && ok
}

// interruptGrace is how long dcp waits after a SIGINT before passing it on.
const interruptGrace = 2 * time.Second

// runChild runs argv with env and stdio attached and returns its exit code.
// SIGTERM and SIGHUP are passed on. Ctrl-C in the terminal already reaches the
// app (same process group), so a SIGINT is passed on only if the app is still
// running after interruptGrace (it was sent to dcp alone, e.g. kill -INT).
func runChild(argv []string, env []string) int {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "dcp run: starting %s: %v\n", argv[0], err)
		return 127
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	pass := func(sig os.Signal) {
		if err := cmd.Process.Signal(sig); err != nil {
			_ = cmd.Process.Kill()
		}
	}
	var late <-chan time.Time
	for {
		select {
		case sig := <-sigs:
			if sig == os.Interrupt {
				late = time.After(interruptGrace)
				continue
			}
			pass(sig)
		case <-late:
			pass(os.Interrupt)
		case err := <-done:
			var exit *exec.ExitError
			switch {
			case err == nil:
				return 0
			case errors.As(err, &exit) && exit.ExitCode() >= 0:
				return exit.ExitCode()
			default:
				return 1 // ended by a signal, or Wait failed
			}
		}
	}
}
