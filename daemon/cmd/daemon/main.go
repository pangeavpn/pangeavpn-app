package main

//go:generate goversioninfo -platform-specific

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/anytls"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/cloak"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/nicpin"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/reality"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/sbrelay"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/shadowsocks"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/snowflake"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/splittunnel"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/splittunnel/egress"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/splittunnel/procmatch"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/wg"
)

const (
	daemonAddr            = "127.0.0.1:8787"
	shutdownTimeout       = 12 * time.Second
	shutdownGraceTimeout  = 30 * time.Second
	readHeaderTimeout     = 5 * time.Second
	requestReadTimeout    = 15 * time.Second
	writeTimeout          = 30 * time.Second
	idleConnectionTimeout = 60 * time.Second
)

type daemonRuntime struct {
	service     *api.Service
	splitTunnel *splittunnel.Controller
	server      *http.Server
	listener    net.Listener
	serveErr    <-chan error
	cancel      context.CancelFunc
}

func main() {
	// The macOS egress broker is this binary re-executed by the daemon itself; it must
	// never start a second daemon.
	if hasFlag("--split-egress-broker") {
		os.Exit(egress.RunBroker())
	}
	if hasFlag("--clear-killswitch") {
		os.Exit(clearKillSwitchCommand())
	}
	if hasFlag("--arm-boot-lock") {
		os.Exit(armBootLockCommand())
	}
	if shouldRunAsService() {
		if err := runService(); err != nil {
			log.Fatalf("run service: %v", err)
		}
		return
	}

	if err := runInteractive(); err != nil {
		log.Fatalf("run daemon: %v", err)
	}
}

func hasFlag(name string) bool {
	return slices.ContainsFunc(os.Args[1:], func(arg string) bool {
		return strings.EqualFold(strings.TrimSpace(arg), name)
	})
}

// clearKillSwitchCommand is the uninstaller's way to lower a lock the daemon
// deliberately leaves behind on every exit that is not a user Disconnect.
func clearKillSwitchCommand() int {
	logKillSwitchWarnings()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// The settings name the user's apps and never depend on the lock, so they go first.
	splitErr := forgetSplitTunnel()
	if splitErr != nil {
		log.Printf("forget split tunnel settings: %v", splitErr)
	}
	// A daemon killed before closing its dialer leaves the macOS scoped default route behind.
	egress.RemoveOrphanedRoutes(log.Printf)
	nicpin.RemoveOrphans()
	if err := clearKillSwitch(ctx); err != nil {
		log.Printf("clear kill switch: %v", err)
		return 1
	}
	// Nor did a killed daemon undo its routing rules, which would leave the host without IPv6.
	restoreNetwork()
	if err := forgetSession(); err != nil {
		log.Printf("forget session: %v", err)
		return 1
	}
	if splitErr != nil {
		return 1
	}
	log.Printf("kill switch cleared")
	return 0
}

// Indirected for tests.
var (
	clearKillSwitch   = func(ctx context.Context) error { return platform.NewKillSwitch().Clear(ctx) }
	forgetSession     = api.ForgetSession
	forgetSplitTunnel = api.ForgetSplitTunnel
	restoreNetwork    = wg.RestoreOrphanedState
)

// logKillSwitchWarnings sends degraded-clear warnings, such as a Windows setting
// left unrestored, and what the clear gave back to the output the uninstaller logs.
func logKillSwitchWarnings() {
	platform.KillSwitchWarnf = log.Printf
	platform.KillSwitchInfof = log.Printf
}

func runInteractive() error {
	runtime, err := startDaemonRuntime()
	if err != nil {
		return err
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	var serveErr error
	select {
	case <-sigCh:
	case serveErr = <-runtime.serveErr:
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	stopErr := stopDaemonRuntime(shutdownCtx, runtime)
	if serveErr != nil {
		serveErr = fmt.Errorf("http server stopped: %w", serveErr)
	}
	return errors.Join(serveErr, stopErr)
}

func stopDaemonRuntime(ctx context.Context, runtime *daemonRuntime) error {
	done := make(chan error, 1)
	go func() {
		done <- runtime.Stop(ctx)
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}

	// Teardown (kill switch rules, routes, tun adapter) may still be mid-flight
	// in the goroutine above; exiting now would abandon it, not just cancel it.
	log.Printf("daemon shutdown exceeded %s, waiting up to %s more for teardown to finish", shutdownTimeout, shutdownGraceTimeout)
	select {
	case err := <-done:
		return err
	case <-time.After(shutdownGraceTimeout):
		return fmt.Errorf("daemon shutdown abandoned after %s: kill switch/routes/tun adapter teardown may be incomplete", shutdownTimeout+shutdownGraceTimeout)
	}
}

func startDaemonRuntime() (*daemonRuntime, error) {
	// Attached before anything that can fail, so the most common startup errors land in
	// daemon.log and the crash log rather than a --service-mode stderr that doesn't exist.
	logs := state.NewLogStore(4000)
	attachLogFile(logs)
	log.SetOutput(os.Stderr)
	logs.Add(state.LogInfo, state.SourceDaemon, "daemon booting")

	tokenPath, err := platform.TokenPath()
	if err != nil {
		return nil, fmt.Errorf("resolve token path: %w", err)
	}

	configPath, err := platform.ConfigPath()
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}

	token, err := auth.LoadOrCreateToken(tokenPath)
	if err != nil {
		return nil, fmt.Errorf("load token: %w", err)
	}

	// A previous daemon process may have died mid-session; restore whatever
	// network state it left behind before serving any new requests.
	wg.RestoreOrphanedState()
	egress.RemoveOrphanedRoutes(func(format string, args ...any) {
		logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(format, args...))
	})
	nicpin.RemoveOrphans()

	machine := state.NewMachine()
	configStore, err := state.NewConfigStore(configPath)
	if err != nil {
		return nil, fmt.Errorf("init config store: %w", err)
	}

	cloakManager := cloak.NewManager(logs)
	naiveManager := newNaiveManager(logs)
	// Without -tags with_utls, sing-box's TLS layer returns a clean
	// "rebuild with -tags with_utls" error on Start, so no stub is needed.
	realityManager := reality.NewManager(logs)
	hysteria2Manager := sbrelay.NewHysteria2(logs)
	shadowsocksManager := shadowsocks.NewManager(logs)
	anytlsManager := anytls.NewManager(logs)
	snowflakeManager := snowflake.NewManager(logs)
	wgManager := wg.NewManager(logs)
	killSwitch := platform.NewKillSwitch()
	// An unresolvable permit host is skipped rather than failing Enable; surface
	// it so a transport quietly losing its permit stays visible.
	platform.EndpointResolveWarn = func(host string, err error) {
		if !resolveWarningIsNew(host, err) {
			return
		}
		logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch could not resolve permit host %s, skipping: %v", host, err))
	}
	// Degraded-but-closed: the lock holds but something is off. These become
	// leaks later, so they must not stay silent.
	platform.KillSwitchWarnf = func(format string, args ...any) {
		logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(format, args...))
	}
	platform.KillSwitchInfof = func(format string, args ...any) {
		logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf(format, args...))
	}
	prepareLock(killSwitch, logs)
	service := api.NewService(machine, logs, configStore, cloakManager, naiveManager, realityManager, hysteria2Manager, shadowsocksManager, anytlsManager, snowflakeManager, wgManager, killSwitch)
	platform.RefusedAddress = service.IsStoredResolver

	service.SetShadowsocksProxy(shadowsocks.NewProxyManager(logs))
	service.SetRealityProxy(reality.NewProxyManager(logs))
	splitTunnel := wireSplitTunnel(service, logs, wgManager, killSwitch)

	// Per-network last-good-transport cache is a best-effort optimization; a
	// failure to open it just leaves auto-connect walking the full cascade.
	if memPath, pathErr := platform.TransportMemoryPath(); pathErr != nil {
		logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("transport memory disabled: %v", pathErr))
	} else if memStore, storeErr := state.NewTransportMemoryStore(memPath); storeErr != nil {
		logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("transport memory disabled: %v", storeErr))
	} else {
		service.SetTransportMemory(memStore)
	}

	handler := api.NewHandler(token, service)
	server := &http.Server{
		Addr:              daemonAddr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       requestReadTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleConnectionTimeout,
		MaxHeaderBytes:    16 << 10,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		// Straight to the log store: stderr is the crash log by now, so a
		// bare return leaves the supervisor's log showing nothing at all.
		detail := describeListenError(server.Addr, err)
		logs.Add(state.LogError, state.SourceDaemon, detail)
		return nil, errors.New(detail)
	}

	ctx, cancel := context.WithCancel(context.Background())
	service.StartBackground(ctx)

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("daemon listening on %s", server.Addr)
		log.Printf("token file: %s", tokenPath)
		log.Printf("config file: %s", configPath)
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
			err = nil
		} else if err != nil {
			log.Printf("http server error: %v", err)
		}
		serveErr <- err
		close(serveErr)
	}()

	return &daemonRuntime{
		service:     service,
		splitTunnel: splitTunnel,
		server:      server,
		listener:    listener,
		serveErr:    serveErr,
		cancel:      cancel,
	}, nil
}

// wireSplitTunnel hands the service its stored split-tunnel settings and, where the
// WireGuard manager can wrap its TUN, the engine that keeps excluded apps off the tunnel.
func wireSplitTunnel(service *api.Service, logs *state.LogStore, wgManager wg.Manager, killSwitch platform.KillSwitch) *splittunnel.Controller {
	storePath, err := api.SplitTunnelStorePath()
	if err != nil {
		logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("split tunnel settings cannot be saved: %v", err))
	}
	hooker, ok := wgManager.(interface{ SetSplitTunnelHook(wg.SplitTunnelHook) })
	if !ok {
		service.SetSplitTunnel(nil, storePath)
		return nil
	}
	logf := func(format string, args ...any) {
		logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf(format, args...))
	}
	var never []string
	if self, err := os.Executable(); err == nil {
		never = append(never, self)
	}
	permit := func(context.Context, bool) error {
		return errors.New("this kill switch cannot let split-tunnel traffic out")
	}
	if permitter, ok := killSwitch.(platform.SplitTunnelPermitter); ok {
		permit = permitter.SetSplitEgress
	}
	controller := splittunnel.NewController(splittunnel.ControllerOptions{
		NewClassifier: func() (procmatch.Classifier, error) {
			return procmatch.NewClassifier(procmatch.Options{SelfPID: os.Getpid(), NeverBypass: never, Logf: logf})
		},
		NewEgress: func() (egress.Dialer, error) {
			opts := egress.Options{Logf: logf}
			if runtime.GOOS == "darwin" {
				gid, err := platform.SplitEgressGroupID()
				if err != nil {
					return nil, err
				}
				opts.BrokerGID = gid
			}
			return egress.New(opts)
		},
		SetEgressPermit: permit,
		Logf:            logf,
	})
	hooker.SetSplitTunnelHook(controller)
	service.SetSplitTunnel(controller, storePath)
	return controller
}

func (r *daemonRuntime) Stop(ctx context.Context) error {
	if r == nil {
		return nil
	}

	if r.cancel != nil {
		r.cancel()
	}

	var stopErrors []error
	// Stop admitting API work before the final disconnect. Close also cancels
	// active request contexts, while Disconnect cancels an in-flight Connect.
	if r.server != nil {
		if err := r.server.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			stopErrors = append(stopErrors, fmt.Errorf("close http server: %w", err))
		}
	} else if r.listener != nil {
		if err := r.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			stopErrors = append(stopErrors, fmt.Errorf("close http listener: %w", err))
		}
	}

	if r.service != nil {
		if err := r.service.Shutdown(ctx); err != nil {
			stopErrors = append(stopErrors, fmt.Errorf("disconnect VPN: %w", err))
		}
	}
	// After the tunnel is down: Close withdraws the off-tunnel egress permit, which no
	// later process would ever re-arm.
	if r.splitTunnel != nil {
		closed := make(chan error, 1)
		go func() { closed <- r.splitTunnel.Close() }()
		select {
		case err := <-closed:
			if err != nil {
				stopErrors = append(stopErrors, fmt.Errorf("close split tunnel: %w", err))
			}
		case <-ctx.Done():
		}
	}
	return errors.Join(stopErrors...)
}

// prepareLock runs at every start, long before anyone connects: what it does only helps against
// connections that are opened after it.
func prepareLock(killSwitch platform.KillSwitch, logs *state.LogStore) {
	preparer, ok := killSwitch.(platform.Preparer)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := preparer.Prepare(ctx); err != nil {
		logs.Add(state.LogWarn, state.SourceDaemon, err.Error())
	}
}

// armBootLockCommand is what the Linux boot unit runs before the network comes
// up: re-apply whatever lock the last session left, using only what is on disk.
func armBootLockCommand() int {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := api.ArmBootLock(ctx, platform.NewKillSwitch()); err != nil {
		log.Printf("arm boot lock: %v", err)
		return 1
	}
	log.Printf("boot lock reconciled")
	return 0
}
