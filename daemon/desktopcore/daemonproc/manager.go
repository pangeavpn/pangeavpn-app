package daemonproc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
)

const (
	macLaunchDaemonLabel       = "com.pangea.pangeavpn.daemon"
	macLaunchDaemonPlist       = "/Library/LaunchDaemons/" + macLaunchDaemonLabel + ".plist"
	macSystemSupportDir        = "/Library/Application Support/PangeaVPN"
	macElevationRetryBackoffMs = 10000

	reachableAttempts = 40
	reachableInterval = 250 * time.Millisecond
)

var errNoStatus = errors.New("daemonproc: no status probe")

// EnsureOptions is EnsureDaemonOptions.
type EnsureOptions struct {
	ForceRestart bool
}

type ensureTask struct {
	done         chan struct{}
	err          error
	forceRestart bool
}

// Manager is DaemonProcessManager.
type Manager struct {
	deps Deps

	mu                          sync.Mutex
	child                       Child
	childGeneration             int
	ensureInFlight              *ensureTask
	lastMacElevationFailureAtMs int64
}

// NewManager returns a manager over deps (zero fields are the real thing).
func NewManager(deps Deps) *Manager {
	return &Manager{deps: deps.withDefaults()}
}

func (m *Manager) warnf(format string, args ...any) { m.deps.Warnf(format, args...) }

// openDaemonLogStdio opens the daemon's log for its stdout and stderr; nil
// means stdio "ignore".
func (m *Manager) openDaemonLogStdio() *os.File {
	f, err := func() (*os.File, error) {
		dir := m.deps.Paths.AppSupportDir()
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return nil, err
		}
		logPath := platform.JoinPath(dir, "daemon.log")
		f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
		if err != nil {
			return nil, err
		}
		stamp := m.deps.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		if _, err := fmt.Fprintf(f, "\n--- daemon spawn %s (pid parent %d) ---\n", stamp, m.deps.Pid); err != nil {
			return nil, errors.Join(err, f.Close())
		}
		return f, nil
	}()
	if err != nil {
		m.warnf("could not open daemon log; falling back to stdio:ignore %v", err)
		return nil
	}
	return f
}

func jsNullableInt(v *int) string {
	if v == nil {
		return "null"
	}
	return fmt.Sprint(*v)
}

func jsNullableString(s string) string {
	if s == "" {
		return "null"
	}
	return s
}

// spawnChild is `this.child = spawn(...)` with attachExitLogger and the
// generation check that forgets the child once it exits, unless a newer one
// replaced it. killFirst is startMacDaemonChild's `this.child?.kill()`.
//
// The lock is held across Start so the exit handler, which takes it, runs
// after this.child is set, as Node's event loop guaranteed. A Runner must
// therefore deliver onExit from another goroutine.
func (m *Manager) spawnChild(cmd Command, label string, killFirst bool) {
	if cmd.Log != nil {
		// The child holds its own copy of the descriptor.
		defer func() {
			if err := cmd.Log.Close(); err != nil {
				m.warnf("could not close the daemon log %v", err)
			}
		}()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if killFirst && m.child != nil {
		m.child.Kill()
	}
	m.childGeneration++
	generation := m.childGeneration
	m.child = m.deps.Runner.Start(cmd, func(info ExitInfo) {
		m.warnf("[daemon %s] exited code=%s signal=%s", label, jsNullableInt(info.Code), jsNullableString(info.Signal))
		m.mu.Lock()
		if generation == m.childGeneration {
			m.child = nil
		}
		m.mu.Unlock()
	}, func(err error) {
		m.warnf("[daemon %s] spawn error %v", label, err)
	})
}

// EnsureRunning is ensureRunning: concurrent calls share one run, except
// that a forced restart never settles for a pending unforced one.
func (m *Manager) EnsureRunning(ctx context.Context, options EnsureOptions) error {
	forceRestart := options.ForceRestart
	m.mu.Lock()
	if task := m.ensureInFlight; task != nil {
		m.mu.Unlock()
		// A pending non-force run can't be trusted to have restarted anything; wait, then retry for real.
		if forceRestart && !task.forceRestart {
			select {
			case <-task.done:
			case <-ctx.Done():
				return ctx.Err()
			}
			return m.EnsureRunning(ctx, options)
		}
		return waitTask(ctx, task)
	}

	task := &ensureTask{done: make(chan struct{}), forceRestart: forceRestart}
	m.ensureInFlight = task
	m.mu.Unlock()

	// The run is shared, so one caller giving up must not cancel it for the
	// others: like the TS promise, it runs to the end.
	go func() {
		err := m.ensureRunningInternal(context.WithoutCancel(ctx), forceRestart)
		m.mu.Lock()
		m.ensureInFlight = nil
		m.mu.Unlock()
		task.err = err
		close(task.done)
	}()
	return waitTask(ctx, task)
}

func waitTask(ctx context.Context, task *ensureTask) error {
	select {
	case <-task.done:
		return task.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RestartElevated is restartElevated: the admin-approved restart of the
// installed service. onElevationComplete runs once the prompt is answered.
func (m *Manager) RestartElevated(ctx context.Context, onElevationComplete func()) error {
	if onElevationComplete == nil {
		onElevationComplete = func() {}
	}
	host := m.deps.Host

	if host.GOOS == "windows" && host.IsPackaged {
		restart := m.restartWindowsDaemonServiceElevated(ctx)
		onElevationComplete()
		if !restart.ok {
			return errors.New(restart.message)
		}
		return m.waitForReachable(ctx)
	}

	if host.GOOS == "darwin" && host.IsPackaged {
		daemonPath, ok := m.resolveDaemonPath()
		if !ok {
			return errors.New("daemon binary not found for this runtime")
		}

		var restart outcome
		var err error
		if m.shouldUseManagedMacLaunchDaemon(daemonPath) && m.hasManagedMacLaunchDaemon() {
			restart, err = m.restartManagedMacLaunchDaemonElevated(ctx)
		} else {
			var macCtx macDaemonContext
			macCtx, err = m.resolveMacUserContext(daemonPath)
			if err == nil {
				restart, err = m.restartProcessElevatedMac(ctx, daemonPath, macCtx)
			}
		}
		if err != nil {
			return err
		}
		onElevationComplete()
		if !restart.ok {
			return errors.New(restart.message)
		}
		return m.waitForReachable(ctx)
	}

	if host.GOOS == "linux" && host.IsPackaged {
		if err := m.deps.Paths.EnsureUserRuntimeFiles(); err != nil {
			return err
		}
		restart := m.restartLinuxDaemonServiceElevated(ctx)
		onElevationComplete()
		if !restart.ok {
			return errors.New(restart.message)
		}
		return m.waitForReachable(ctx)
	}

	return m.EnsureRunning(ctx, EnsureOptions{ForceRestart: true})
}

func (m *Manager) ensureRunningInternal(ctx context.Context, forceRestart bool) error {
	host := m.deps.Host

	if host.GOOS == "windows" && host.IsPackaged {
		serviceStart := m.ensureWindowsDaemonServiceRunning(ctx)
		if !serviceStart.ok {
			return errors.New(serviceStart.message)
		}
		// The service is up on most launches, and every hub request of a launch waits
		// for this. A forced restart does not ask at once: the old daemon might answer.
		if !forceRestart && m.safeAPIReady(ctx) {
			return nil
		}

		return m.waitForReachable(ctx)
	}

	if host.GOOS == "darwin" && host.IsPackaged {
		return m.ensureMacPackagedRunning(ctx, forceRestart)
	}

	if host.GOOS == "linux" && host.IsPackaged {
		return m.ensureLinuxPackagedRunning(ctx, forceRestart)
	}

	if m.reuseOrKillStaleChild(ctx, forceRestart) {
		return nil
	}

	if !host.IsPackaged && host.GOOS != "windows" {
		return nil
	}

	// Packaged win32/darwin/linux, and dev-mode darwin/linux, all return
	// above — only win32 dev mode (and packaged builds on another OS)
	// reaches here.
	daemonPath, ok := m.resolveDaemonPath()
	if !ok {
		return errors.New("daemon binary not found for this runtime")
	}

	elevate := m.startProcessElevatedWindows(ctx, daemonPath, nil)
	if !elevate.ok {
		return errors.New(elevate.message)
	}

	return m.waitForReachable(ctx)
}

// ensureLinuxPackagedRunning: a systemd-managed root daemon owns
// /etc/pangeavpn and the shared port; a second unprivileged copy can't
// manage the kill switch and fights it for state.
func (m *Manager) ensureLinuxPackagedRunning(ctx context.Context, forceRestart bool) error {
	if m.deps.Paths.HasManagedLinuxDaemonService() {
		online := m.safeAPIReady(ctx)
		if !forceRestart && online {
			return nil
		}
		if err := m.waitForReachable(ctx); err != nil {
			return errors.New("PangeaVPN service is installed but not reachable. If you were just added to the " +
				"pangeavpn group, log out and back in, then try again, or use Restart daemon.")
		}
		return nil
	}

	// No managed service installed (a manual/dev install) — fall back to
	// running the bundled daemon directly, as before.
	daemonPath, ok := m.resolveDaemonPath()
	if !ok {
		return errors.New("daemon binary not found for this runtime")
	}

	if m.reuseOrKillStaleChild(ctx, forceRestart) {
		return nil
	}

	m.spawnChild(Command{Name: daemonPath, WindowsHide: true, Log: m.openDaemonLogStdio()}, "linux", false)

	return m.waitForReachable(ctx)
}

func (m *Manager) ensureMacPackagedRunning(ctx context.Context, forceRestart bool) error {
	daemonPath, ok := m.resolveDaemonPath()
	if !ok {
		return errors.New("daemon binary not found for this runtime")
	}

	m.stripMacQuarantine(ctx, daemonPath)

	if m.shouldUseManagedMacLaunchDaemon(daemonPath) && m.hasManagedMacLaunchDaemon() {
		online := m.safeAPIReady(ctx)
		if !forceRestart && online {
			return nil
		}
		if !online && m.DaemonTokenUnreadable() {
			return &store.DaemonNotReadyError{Message: store.TokenPermissionMessageFor(m.deps.Host.GOOS)}
		}

		// Kickstarting a system-domain service needs root, so from the app it mostly
		// fails; a daemon that is down gets respawned by launchd's KeepAlive instead.
		restarted := m.kickstartManagedMacLaunchDaemon(ctx)
		if forceRestart && !restarted && online {
			return errors.New("Restarting PangeaVPN's background service needs administrator approval. Use Restart service.")
		}
		if err := m.waitForReachable(ctx); err != nil {
			return errors.New(m.describeUnreachableManagedMacLaunchDaemon(ctx))
		}
		return nil
	}

	if err := m.deps.Paths.EnsureUserRuntimeFiles(); err != nil {
		// Token not readable yet is expected right after boot; anything else
		// (permissions, corrupt config) is a real failure the caller must see.
		if !isTokenNotReadyError(err) {
			return err
		}
	}
	online := m.safeAPIReady(ctx)
	if !forceRestart && online {
		return nil
	}

	allowUnelevatedFallback := m.shouldUseUnelevatedMacFallback(daemonPath)
	m.mu.Lock()
	backoffActive := m.deps.Now().UnixMilli()-m.lastMacElevationFailureAtMs < macElevationRetryBackoffMs
	m.mu.Unlock()
	if backoffActive && !allowUnelevatedFallback {
		return errors.New("Previous daemon elevation failed. Wait a few seconds and retry.")
	}

	macCtx, err := m.resolveMacUserContext(daemonPath)
	if err != nil {
		return err
	}
	switch {
	case m.deps.Getuid() == 0:
		m.startMacDaemonChild(daemonPath, macCtx)
	case backoffActive && allowUnelevatedFallback:
		// Recently declined/failed; don't re-prompt the user, just fall back.
		m.warnf("skipping repeated admin prompt after a recent elevation failure; starting non-root daemon fallback")
		m.startMacDaemonChild(daemonPath, macCtx)
		return m.waitForReachable(ctx)
	default:
		elevate, err := m.restartProcessElevatedMac(ctx, daemonPath, macCtx)
		if err != nil {
			return err
		}
		if !elevate.ok {
			m.mu.Lock()
			m.lastMacElevationFailureAtMs = m.deps.Now().UnixMilli()
			m.mu.Unlock()
			if allowUnelevatedFallback {
				m.warnf("daemon elevation failed (%s); starting non-root daemon fallback", elevate.message)
				m.startMacDaemonChild(daemonPath, macCtx)
				return m.waitForReachable(ctx)
			}
			return errors.New(elevate.message)
		}
		m.mu.Lock()
		m.lastMacElevationFailureAtMs = 0
		m.mu.Unlock()
	}

	return m.waitForReachable(ctx)
}

// withEnv is { ...process.env, ...overrides } as a list: the later entry
// wins for a repeated key, as os/exec applies it.
func withEnv(base []string, overrides ...string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	out = append(out, base...)
	return append(out, overrides...)
}

func (m *Manager) startMacDaemonChild(daemonPath string, macCtx macDaemonContext) {
	m.spawnChild(Command{
		Name:        daemonPath,
		WindowsHide: true,
		Log:         m.openDaemonLogStdio(),
		Env: withEnv(m.deps.Environ(),
			"HOME="+macCtx.home,
			"USER="+macCtx.user,
			"LOGNAME="+macCtx.user,
			"PANGEA_APP_SUPPORT_DIR="+macCtx.appSupportDir,
		),
	}, "mac-child", true)
}

// Stop is stop(): forget and kill the child this manager started.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.childGeneration++
	if m.child != nil {
		m.child.Kill()
		m.child = nil
	}
}

// reuseOrKillStaleChild is true when the caller should return without
// spawning: already reachable, or an existing child is still trusted. Kills
// a stale child otherwise.
func (m *Manager) reuseOrKillStaleChild(ctx context.Context, forceRestart bool) bool {
	online := m.safeAPIReady(ctx)
	if !forceRestart && online {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.child != nil && !forceRestart {
		return true
	}
	if m.child != nil && forceRestart {
		m.child.Kill()
		m.child = nil
	}
	return false
}

func (m *Manager) safeAPIReady(ctx context.Context) bool {
	return m.deps.Status(ctx) == nil
}

func (m *Manager) waitForReachable(ctx context.Context) error {
	for attempt := 0; attempt < reachableAttempts; attempt++ {
		if err := m.deps.Sleep(ctx, reachableInterval); err != nil {
			return err
		}
		if m.safeAPIReady(ctx) {
			return nil
		}
	}

	return errors.New("daemon did not become reachable")
}

func (m *Manager) resolveDaemonPath() (string, bool) {
	host := m.deps.Host
	if host.IsPackaged {
		return m.deps.Paths.ResolveBundledDaemonPath()
	}

	var candidates []string
	if host.GOOS == "windows" {
		// app.getAppPath() is fixed by the app, not by the process's (attacker-controllable) cwd.
		trustedRoot := platform.ResolvePath(host.AppPath, "..", "..")
		cwd := m.deps.Cwd()
		var cwdCandidates []string
		for _, candidate := range []string{
			platform.ResolvePath(cwd, "..", "..", "daemon", "bin", "PangeaDaemon.exe"),
			platform.ResolvePath(cwd, "daemon", "bin", "PangeaDaemon.exe"),
		} {
			if insideDir(trustedRoot, candidate) {
				cwdCandidates = append(cwdCandidates, candidate)
			}
		}

		candidates = append(candidates, platform.ResolvePath(host.AppPath, "..", "..", "daemon", "bin", "PangeaDaemon.exe"))
		candidates = append(candidates, cwdCandidates...)
	}

	for _, candidate := range candidates {
		if m.deps.exists(candidate) {
			return candidate, true
		}
	}
	return "", false
}

// insideDir is `relative === "" || (!relative.startsWith("..") &&
// !path.isAbsolute(relative))` over path.relative(root, candidate). Where
// no relative path exists (another drive) Node returned the absolute
// candidate, which the check refused.
func insideDir(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if relative == "." {
		relative = ""
	}
	return relative == "" || (!strings.HasPrefix(relative, "..") && !filepath.IsAbs(relative))
}

// isTokenNotReadyError: the root daemon has not written its token yet; a
// real failure must not be mistaken for it, or callers swallow it instead
// of retrying.
func isTokenNotReadyError(err error) bool {
	var notReady *store.DaemonNotReadyError
	return errors.As(err, &notReady)
}

// DaemonTokenUnreadable is daemonTokenUnreadable: the daemon's token is
// there but this account may not read it.
func (m *Manager) DaemonTokenUnreadable() bool {
	err := m.deps.CanRead(m.deps.Paths.TokenPath())
	if err == nil {
		return false
	}
	return errors.Is(err, fs.ErrPermission)
}
