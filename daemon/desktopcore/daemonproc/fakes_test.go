package daemonproc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
)

// call is one process the manager ran or started, or a child it killed.
type call struct {
	kind string // "run", "start", "kill"
	name string
	args []string
	cmd  Command
}

func (c call) String() string { return c.kind + " " + c.name + " " + strings.Join(c.args, " ") }

// reply scripts what a command returns: the first reply whose prefix
// matches "name|arg1|arg2..." answers.
type reply struct {
	prefix string
	status *int
	stdout string
	stderr string
	err    error
}

func exit(code int) *int { return &code }

type fakeChild struct {
	name   string
	runner *fakeRunner
}

func (c *fakeChild) Kill() {
	c.runner.mu.Lock()
	defer c.runner.mu.Unlock()
	c.runner.calls = append(c.runner.calls, call{kind: "kill", name: c.name})
}

type fakeRunner struct {
	mu       sync.Mutex
	replies  []reply
	calls    []call
	exits    []func(ExitInfo)
	startErr error
}

func (r *fakeRunner) Run(_ context.Context, c Command) Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call{kind: "run", name: c.Name, args: c.Args, cmd: c})
	key := strings.Join(append([]string{c.Name}, c.Args...), "|")
	for _, rep := range r.replies {
		if strings.HasPrefix(key, rep.prefix) {
			if rep.err != nil {
				return Result{Err: rep.err}
			}
			return Result{Status: rep.status, Stdout: []byte(rep.stdout), Stderr: []byte(rep.stderr)}
		}
	}
	return Result{Status: exit(0)}
}

func (r *fakeRunner) Start(c Command, onExit func(ExitInfo), onError func(error)) Child {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call{kind: "start", name: c.Name, args: c.Args, cmd: c})
	if r.startErr != nil {
		onError(r.startErr)
		return &fakeChild{name: c.Name, runner: r}
	}
	r.exits = append(r.exits, onExit)
	return &fakeChild{name: c.Name, runner: r}
}

// exitChild delivers the i-th started child's exit, from another goroutine
// as os/exec does.
func (r *fakeRunner) exitChild(i int, info ExitInfo) {
	r.mu.Lock()
	fn := r.exits[i]
	r.mu.Unlock()
	done := make(chan struct{})
	go func() { fn(info); close(done) }()
	<-done
}

func (r *fakeRunner) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.calls))
	for i, c := range r.calls {
		out[i] = c.String()
	}
	return out
}

func (r *fakeRunner) find(kind, name string) (call, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if c.kind == kind && c.name == name {
			return c, true
		}
	}
	return call{}, false
}

// fakePaths stands in for platform.Host's paths.
type fakePaths struct {
	appSupport   string
	tokenPath    string
	managedLinux bool
	ensureErr    error
	ensureCalls  int
	daemon       string
	daemonFound  bool
}

func (p *fakePaths) AppSupportDir() string              { return p.appSupport }
func (p *fakePaths) TokenPath() string                  { return p.tokenPath }
func (p *fakePaths) HasManagedLinuxDaemonService() bool { return p.managedLinux }
func (p *fakePaths) EnsureUserRuntimeFiles() error {
	p.ensureCalls++
	return p.ensureErr
}
func (p *fakePaths) ResolveBundledDaemonPath() (string, bool) { return p.daemon, p.daemonFound }

type fileInfo struct{ mode fs.FileMode }

func (f fileInfo) Name() string       { return "daemon" }
func (f fileInfo) Size() int64        { return 0 }
func (f fileInfo) Mode() fs.FileMode  { return f.mode }
func (f fileInfo) ModTime() time.Time { return time.Time{} }
func (f fileInfo) IsDir() bool        { return false }
func (f fileInfo) Sys() any           { return nil }

// rig is a manager over fakes, with the daemon's reachability scripted:
// each status probe takes the next answer, the last one repeating.
type rig struct {
	t        *testing.T
	runner   *fakeRunner
	paths    *fakePaths
	statuses []bool
	probes   int
	now      int64
	warnings []string
	exists   map[string]bool
	env      map[string]string
	m        *Manager
	mu       sync.Mutex
}

func newRig(t *testing.T, goos string, packaged bool, configure func(*rig, *Deps)) *rig {
	t.Helper()
	r := &rig{
		t:        t,
		runner:   &fakeRunner{},
		paths:    &fakePaths{appSupport: t.TempDir(), tokenPath: "/token"},
		statuses: []bool{false},
		now:      1_800_000_000_000,
		exists:   map[string]bool{},
		env:      map[string]string{},
	}
	deps := Deps{
		Host: platform.Host{
			GOOS: goos, IsPackaged: packaged, Home: "/Users/alice",
			ExecPath: "/Applications/PangeaVPN.app/Contents/MacOS/PangeaVPN",
			Getenv: func(k string) (string, bool) {
				v, ok := r.env[k]
				return v, ok
			},
			Exists: func(p string) bool { return r.exists[p] },
		},
		Runner: r.runner,
		Status: func(context.Context) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			up := r.statuses[min(r.probes, len(r.statuses)-1)]
			r.probes++
			if !up {
				return errors.New("connection refused")
			}
			return nil
		},
		Now:      func() time.Time { return time.UnixMilli(r.now) },
		Sleep:    func(context.Context, time.Duration) error { return nil },
		Getuid:   func() int { return 501 },
		Username: func() (string, error) { return "alice", nil },
		Cwd:      func() string { return "/" },
		Environ:  func() []string { return []string{"PATH=/usr/bin", "HOME=/somewhere"} },
		Pid:      4242,
		Lstat:    func(string) (fs.FileInfo, error) { return fileInfo{mode: 0o755}, nil },
		CanRead:  func(string) error { return nil },
		Warnf: func(format string, args ...any) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.warnings = append(r.warnings, fmt.Sprintf(format, args...))
		},
	}
	deps.Paths = r.paths
	if configure != nil {
		configure(r, &deps)
	}
	r.m = NewManager(deps)
	return r
}

func (r *rig) ensure(force bool) error {
	return r.m.EnsureRunning(context.Background(), EnsureOptions{ForceRestart: force})
}

func (r *rig) restart() (error, int) {
	elevated := 0
	err := r.m.RestartElevated(context.Background(), func() { elevated++ })
	return err, elevated
}

func wantErr(t *testing.T, err error, msg string) {
	t.Helper()
	if err == nil || err.Error() != msg {
		t.Fatalf("err = %v, want %q", err, msg)
	}
}
