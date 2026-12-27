package mainproc

import (
	"context"
	"encoding/json"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/appcatalog"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// Everything main.ts reached outside itself comes in through Deps: Electron
// (Host), the daemon, the hub client, the files it kept, and the modules it
// imported that touch the machine. Each interface is what main.ts called,
// with the Go port's own signatures, so the real types satisfy them as they
// are; the differential replay (mainproc_differential_test.go) satisfies
// them with fakes that answer as the TS recorder's stubs do.
//
// Blocking methods are called off the main loop (see Main.await), as their
// TS counterparts were awaited. Callbacks a dependency makes into the main
// process (an API client hook, a network change, a loopback code) may come
// from any goroutine: the port posts them to the loop.

// Daemon is the DaemonClient main.ts held. *daemonclient.DaemonClient
// satisfies it.
type Daemon interface {
	dhub.PostQuantumProvider
	// GetStatusJSON is getStatus with the reply as the daemon wrote it:
	// main.ts handed it to the renderer whole.
	GetStatusJSON(ctx context.Context) (json.RawMessage, error)
	Connect(ctx context.Context, profileID string, opts daemonclient.ConnectOptions) (daemonclient.OkResponse, error)
	Switch(ctx context.Context, profileID string, opts daemonclient.ConnectOptions) (daemonclient.OkResponse, error)
	Disconnect(ctx context.Context, opts daemonclient.DisconnectOptions) (daemonclient.OkResponse, error)
	GetLogs(ctx context.Context, since *float64) (json.RawMessage, error)
	GetFileLogs(ctx context.Context, maxBytes *float64) (json.RawMessage, error)
	GetCrashLog(ctx context.Context, maxBytes *float64) (string, error)
	GetConfig(ctx context.Context) (json.RawMessage, error)
	SetConfig(ctx context.Context, profiles json.RawMessage) (daemonclient.OkResponse, error)
	// Survey asks, from outside any tunnel, how the network treats each name.
	Survey(ctx context.Context, targets []profile.SurveyTarget) ([]string, error)
	PermitHosts(ctx context.Context, hosts []string) (daemonclient.OkResponse, error)
	EngageKillSwitch(ctx context.Context, opts daemonclient.EngageKillSwitchOptions) (daemonclient.OkResponse, error)
	ClearKillSwitch(ctx context.Context) (daemonclient.OkResponse, error)
	ClearTransportMemory(ctx context.Context) (daemonclient.OkResponse, error)
	SelfUninstall(ctx context.Context, appPID float64) (daemonclient.OkResponse, error)
	InstallUpdate(ctx context.Context, pkgPath, sha256 string) error
	GetSplitTunnel(ctx context.Context) (*daemonclient.SplitTunnelConfig, error)
	SetSplitTunnel(ctx context.Context, body daemonclient.SplitTunnelWriteBody, current *daemonclient.SplitTunnelConfig) (*daemonclient.SplitTunnelResult, error)
	StartSsProxy(ctx context.Context, profile daemonclient.SsProxyProfile) (daemonclient.HubProxy, error)
	StopSsProxy(ctx context.Context) (daemonclient.OkResponse, error)
	StartRealityProxy(ctx context.Context, profile daemonclient.RealityProxyProfile) (daemonclient.HubProxy, error)
	StopRealityProxy(ctx context.Context) (daemonclient.OkResponse, error)
}

// DaemonProcess is the DaemonProcessManager. *daemonproc.Manager satisfies it.
type DaemonProcess interface {
	EnsureRunning(ctx context.Context, options daemonproc.EnsureOptions) error
	// RestartElevated calls onElevationComplete (from any goroutine) once the
	// elevation prompt is answered.
	RestartElevated(ctx context.Context, onElevationComplete func()) error
	Stop()
	DaemonTokenUnreadable() bool
}

// API is the PangeaApiClient main.ts held. *api.Client satisfies it.
type API interface {
	GetServers(ctx context.Context) ([]any, error)
	Provision(ctx context.Context, serverID, entryServerID string) (*clientkit.OrderedJSObject, error)
	GetHubIp() (string, bool)
	GetCachedServers() []*clientkit.OrderedJSObject
	GetWireguardMtu() int
	GetCustomDns() []string
	GetHubInTunnel() bool
	RetryHubNow()
	TokenLogin(ctx context.Context, vpnAccessToken string) (*api.TokenLoginResponse, error)
	RegisterDevice(ctx context.Context, identityPubkey, friendlyName string) (*clientkit.OrderedJSObject, error)
	DeregisterDevice(ctx context.Context, identityPubkey string) error
	ClearCache()
	SetIdentityPubkey(pubkey string)
	IdentityPubkey() (string, bool)
	GetLicenseKey() (string, bool)
	SetLicenseKey(key string)
	RevokeAppToken(ctx context.Context) error
	RevokeUnusedAppToken(ctx context.Context, token string) error
	SetNamesWrapKey(key []byte)
	RedeemDesktopLink(ctx context.Context, code string) (*api.RedeemedDesktopLink, error)
	GetSubscription(ctx context.Context) (any, error)
	AnonymousRequest(ctx context.Context, method, route string, body any, timeoutMs float64) (status int, reply any, err error)
	ListDevices(ctx context.Context) ([]any, error)
	RemoveDevice(ctx context.Context, deviceID string) error
	RenameDevice(ctx context.Context, deviceID string, name any) error
	TestHubMethod(method hub.HubMethod) hub.HubMethodTestResult
	HubPathReady() bool

	SetDohEnabled(enabled bool)
	IsDohEnabled() bool
	GetHubMethods() hub.HubMethods
	SetHubMethods(methods hub.HubMethods)
	GetHubStatus() hub.HubStatus
	SetDeadDropEnabled(enabled bool)
	GetDeadDropEnabled() bool
	SetPostQuantumEnabled(enabled bool)
	IsPostQuantumEnabled() bool
	SetWireguardMtu(mtu any) int
	SetCustomDns(value any) ([]string, error)
	SetHubInTunnel(enabled any)

	SetCachedHubIp(ip any)
	SetCachedHubShadowsocks(stored any)
	SetCachedHubReality(stored any)
	SetCachedHubRoutes(stored any)
	SetCachedCdnEdges(stored any)
	SetCachedFrontedEndpoints(stored any)
	SetDeadDropState(seq, lastAttemptMs any)
	SetDeadDropReserveSeq(seq any)
	SetCachedServers(stored any)
	SetCachedSubscription(stored any)

	OnHubIp(fn func(ip string))
	OnHubStatusChanged(fn func(hub.HubStatus))
	OnHubShadowsocksResolved(fn func([]hub.HubShadowsocksCreds))
	OnHubRealityResolved(fn func([]hub.HubRealityCreds))
	OnHubRoutesChanged(fn func(dhub.HubRoutes))
	OnCdnEdgesChanged(fn func(map[string]api.CdnEdge))
	OnFrontedEndpointsResolved(fn func([]string))
	OnDeadDropStateChanged(fn func(api.DeadDropState))
	OnServersResolved(fn func([]*clientkit.OrderedJSObject))
	OnSubscriptionResolved(fn func(*hub.CachedSubscription))

	SetPostQuantum(provider dhub.PostQuantumProvider)
	SetDaemonStarted(started <-chan struct{})
	SetShadowsocksHubProxy(proxy api.ShadowsocksHubProxy)
	SetRealityHubProxy(proxy api.RealityHubProxy)
}

// Auth is auth.ts. *auth.Store satisfies it.
type Auth interface {
	LoginWithToken(vpnAccessToken string, user any) (auth.AuthState, error)
	GetAuthState() auth.AuthState
	Logout()
	SaveLicenseKey(key string) error
	LoadLicenseKey() (string, bool)
	ClearLicenseKey()
	SaveIdentityKeyPair(keys auth.IdentityKeyPair) error
	LoadIdentityKeyPair() (auth.IdentityKeyPair, bool)
	SaveNamesWrapKey(key []byte) error
	LoadNamesWrapKey() ([]byte, bool)
	ClearNamesWrapKey()
}

// Files is the file system as main.ts used it: node:fs/promises, the
// settings file, the secure store and platformPaths.
type Files interface {
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte) error
	Rename(from, to string) error
	MkdirAll(path string) error
	// RemoveAll is fs.rm(path, {recursive: true, force: true}).
	RemoveAll(path string) error
	ReadSettings(paths store.SettingsPaths) (json.RawMessage, error)
	WriteSettings(primary string, settings any) error
	// EnsureUserStateDir creates the user state directory and returns it.
	EnsureUserStateDir() (string, error)
	ReadSecret(path string) (string, bool)
	WriteSecret(path, value string) error
}

// Paths are the directories main.ts read from Electron and platformPaths.
type Paths struct {
	UserStateDir string
	// LegacyStateFile is getLegacyStateFilePath; ok false is null.
	LegacyStateFile func(fileName string) (string, bool)
	AppSupportDir   string
	AppData         string // app.getPath("appData")
	UserData        string // app.getPath("userData")
	Logs            string // app.getPath("logs")
	CrashDumps      string // app.getPath("crashDumps")
	Home            string // os.homedir()
}

// Resources are resourcePaths.ts: each returns ok false where the TS
// returned undefined (no such file in this build).
type Resources interface {
	WindowsAppIconPath() (string, bool)
	TrayIconPath() (string, bool)
	ConnectedTrayIconPath() (string, bool)
	MacAppIconPath() (string, bool)
	DockIconPath(accent string) (string, bool)
}

// LoginItem is loginItem.ts.
type LoginItem interface {
	SetEnabled(enabled bool) error
	IsEnabled() (bool, error)
}

// NetworkWatcher is networkWatcher.ts.
type NetworkWatcher interface {
	Start()
	// OnChange's fn may be called from any goroutine.
	OnChange(fn func())
}

// Loopback is startLoopbackCallback.
type Loopback interface {
	Start(opts app.LoopbackOptions) (LoopbackCallback, error)
}

// LoopbackCallback is one listening wait. OnCode is called once, from any
// goroutine, with the code or with why the wait ended (closed, timed out).
type LoopbackCallback interface {
	Port() int
	OnCode(fn func(code string, err error))
	Close()
}

// DesktopLink is desktopLink.ts's randomness and sealing.
type DesktopLink interface {
	GenerateKeys() (app.DesktopLinkKeys, error)
	NewState() string
	OpenSeal(sealed any, keys app.DesktopLinkKeys) (string, error)
	OpenNamesWrap(sealed any, keys app.DesktopLinkKeys) ([]byte, error)
}

// Diagnostics is diagnosticsReport, diagnosticsSpool and diagnosticsUpload.
type Diagnostics interface {
	Collect(ctx context.Context, sources diag.Sources) (*diag.Payload, error)
	Spool(payload *diag.Payload, dir string) (string, error)
	Upload(ctx context.Context, payload *diag.Payload, options diag.UploadOptions) diag.UploadResult
	WindowsHostSnapshot(ctx context.Context) (string, error)
	// DarwinHostSnapshot is collectDarwinHostSnapshot(targets, snis).
	DarwinHostSnapshot(ctx context.Context, targets []dhub.SniProbeTarget, snis []string) (string, error)
}

// AppCatalog is createAppCatalog(): the split-tunnel app list.
type AppCatalog interface {
	List(refresh bool) ([]appcatalog.AppEntry, error)
	Describe(rules []string) ([]appcatalog.AppEntry, error)
	Icons(keys []string) []appcatalog.AppIcon
	DialogOptions() appcatalog.OpenDialogOptions
	DescribePick(picked string) (appcatalog.BrowseResult, error)
}

// Updater is setupAutoUpdater. Setup is called once, from boot.
type Updater interface {
	Setup(window func() bool, hubReady func() bool, fetchLatest func(ctx context.Context, timeoutMs float64) (int, any, error),
		install func(ctx context.Context, pkgPath, sha256 string) error)
}

// PanicWiper is performPanicWipe.
type PanicWiper func(ctx store.PanicWipeContext, actions store.PanicWipeActions) error

// LogLevel is the console method a line went to.
type LogLevel string

const (
	LevelLog   LogLevel = "log"
	LevelWarn  LogLevel = "warn"
	LevelError LogLevel = "error"
	// LevelInfo is console.info, which the app's log file sink never
	// wrapped (logFileSink.ts: log, warn and error): a line at this level
	// reaches the process's output and nothing else.
	LevelInfo LogLevel = "info"
)

// Deps is everything the main process takes from outside.
type Deps struct {
	Bus  *bridge.Bus
	Host host.Host
	// OnHostEvent subscribes to what the OS did (host.Remote.OnEvent).
	OnHostEvent func(func(host.Event))
	// Loop is the main process's thread; nil makes a real-clock loop that
	// Run drives.
	Loop *loop.Loop
	// Inline runs every blocking dependency call on the loop's own task
	// instead of a goroutine, settling it one macrotask later as before.
	// Only for fakes that answer at once (the differential replay).
	Inline bool

	Daemon        Daemon
	DaemonProcess DaemonProcess
	API           API
	Auth          Auth
	Files         Files
	Paths         Paths
	Resources     Resources
	LoginItem     LoginItem
	Network       NetworkWatcher
	Loopback      Loopback
	DesktopLink   DesktopLink
	Diagnostics   Diagnostics
	// AppCatalog is createAppCatalog's result; nil makes none (the
	// split-tunnel app channels then reject).
	AppCatalog AppCatalog
	Updater    Updater
	PanicWipe  PanicWiper
	// SpawnDetached starts a detached process (panic wipe's cleanup).
	SpawnDetached func(file string, args []string) error
	// InstallLogSink is installConsoleFileSink(dir).
	InstallLogSink func(dir string)
	// Log writes one console line. Parts are strings, numbers, booleans,
	// nil (null) or clientkit.Undefined, as console.log's were once errors
	// are rendered as JS printed them (see errText).
	Log func(level LogLevel, parts []any)

	// X25519 is crypto.generateKeyPairSync("x25519"): raw private and
	// public keys.
	X25519 func() (private, public []byte, err error)
	// Random is Math.random.
	Random func() float64

	// Platform is process.platform ("win32", "darwin", "linux").
	Platform string
	// Arch is process.arch; OSRelease os.release(); ExecPath process.execPath.
	Arch      string
	OSRelease string
	ExecPath  string
	Pid       int
	Argv      []string
	Env       map[string]string
	// Version is app.getVersion(); IsPackaged app.isPackaged.
	Version    string
	IsPackaged bool
}
