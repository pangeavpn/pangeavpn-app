package desktopcore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/mainproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Error codes a front end can switch on. Messages are for logs, not users:
// front ends localise from the code.
const (
	CodeUnknownMethod     = "unknown_method"
	CodeBadArguments      = "bad_arguments"
	CodeDaemonUnavailable = "daemon_unavailable"
	CodeDaemonAuth        = "daemon_auth"
	CodeDaemonRefused     = "daemon_refused"
	CodeDaemonTimeout     = "daemon_timeout"
	CodeTokenPermission   = "daemon_token_permission"
	CodeTransportsFailed  = "transport_exhausted"
	CodeHostOffline       = "host_offline"
	CodeInternal          = "internal"
	// CodeRemote is a rejected IPC channel invoke; the message is the
	// main process's error, as the renderer's promise rejection carried it.
	CodeRemote = "remote"
)

const (
	eventQueueSize        = 64
	defaultStatusInterval = time.Second
	minStatusInterval     = 250 * time.Millisecond
)

// Options configure a Core. Zero values pick the platform defaults.
type Options struct {
	DaemonURL string
	// TokenPaths overrides where daemon tokens are read from (tests, dev).
	TokenPaths []string
	// SignDaemonRequests overrides the HMAC choice; nil means "not on Windows".
	SignDaemonRequests *bool
	// UserRoots overrides the PEM shared with the daemon before a connect.
	UserRoots func() string
	Version   string
	// UserData overrides app.getPath("userData"), where the presenter's
	// localStorage is kept (tests, dev). Empty means platform.DetectHost's.
	UserData string
	// NoMainProcess keeps app.ready from starting the main-process port
	// (tests, tools): the IPC channels then have no handlers.
	NoMainProcess bool
}

// Core is one front end's handle on the control plane. Safe for concurrent
// use: front ends call Call from worker threads and drain NextEvent on one.
type Core struct {
	daemon   *DaemonClient
	version  string
	userData string
	events   chan []byte

	mu          sync.Mutex
	stopWatch   context.CancelFunc
	closed      bool
	lastStatus  []byte
	ui          *uiHost // the presenter, once ui.start ran
	methodTable map[string]method

	// bus carries the Electron IPC channels (bridge.Ch*): the main-process
	// port handles them, and every push is forwarded as an event named
	// after its channel.
	bus *bridge.Bus

	// host is the OS surface main.ts used Electron for, carried out by the
	// shell: calls go out as "host.call" events, answers come back through
	// "host.reply", and OS events through "host.event".
	host *host.Remote

	// main is the main-process port once app.ready ran (see mainprocess.go).
	main          *mainProcess
	noMainProcess bool
	// sink is the main process's console once it started: where a panic the
	// page's loop recovered from is written.
	sink *consoleSink
	// mainHost and mainDeps let a test point the main process at a temporary
	// profile and fakes before it starts.
	mainHost func(platform.Host) platform.Host
	mainDeps func(*mainproc.Deps)
	// preview: the presenter talks to the mock bridge, so no main process.
	preview bool
}

type method func(ctx context.Context, args json.RawMessage) (any, error)

// New builds a Core. It does no I/O; the first Call does.
func New(opts Options) *Core {
	// The interface and the reconnect path both pick nodes, in one process.
	clientkit.SpreadLightLoad()
	url := opts.DaemonURL
	if url == "" {
		url = DefaultDaemonURL
	}
	platformHost := currentHost()
	tokens := func(context.Context) ([]string, error) { return platformHost.ReadDaemonTokens() }
	if opts.TokenPaths != nil {
		paths := opts.TokenPaths
		tokens = func(context.Context) ([]string, error) { return readTokens(paths), nil }
	}
	c := &Core{
		daemon: NewDaemonClient(url, tokens, DaemonClientOptions{
			SignRequests: opts.SignDaemonRequests,
			UserRoots:    opts.UserRoots,
		}),
		version:  opts.Version,
		userData: opts.UserData,
		events:   make(chan []byte, eventQueueSize),
		bus:      bridge.NewBus(),

		noMainProcess: opts.NoMainProcess,
	}
	c.methodTable = c.methods()
	for name, m := range c.uiMethods() {
		c.methodTable[name] = m
	}
	c.bus.Tap(func(channel string, payload json.RawMessage) { c.emit(channel, payload) })
	c.host = host.NewRemote(func(call host.Call) { c.emitReliable("host.call", call) })
	return c
}

// readTokens returns every distinct non-empty token among paths, in order.
func readTokens(paths []string) []string {
	var tokens []string
	for _, p := range paths {
		if raw, err := os.ReadFile(p); err == nil {
			tokens = append(tokens, string(raw))
		}
	}
	return tokens
}

// Host is the shell's OS surface, for the main-process port.
func (c *Core) Host() *host.Remote { return c.host }

// Bus is the IPC bus the main-process port registers its handlers on.
func (c *Core) Bus() *bridge.Bus { return c.bus }

// Close stops background work. Pending NextEvent calls return at timeout.
func (c *Core) Close() {
	c.stopUI()
	c.stopMainProcess()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.stopWatch != nil {
		c.stopWatch()
		c.stopWatch = nil
	}
}

type reply struct {
	OK     bool       `json:"ok"`
	Result any        `json:"result,omitempty"`
	Error  *callError `json:"error,omitempty"`
}

type callError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *callError) Error() string { return e.Code + ": " + e.Message }

// Call runs one method and returns its JSON envelope:
//
//	{"ok":true,"result":...}
//	{"ok":false,"error":{"code":"...","message":"..."}}
//
// It blocks for as long as the method takes (a connect can take minutes), so
// front ends must never call it on their UI thread.
func (c *Core) Call(name string, args []byte) []byte {
	// An IPC channel ("pangea:getServers") takes its arguments as a JSON
	// array, as ipcRenderer.invoke(channel, ...args) did.
	if strings.Contains(name, ":") {
		var list []json.RawMessage
		if len(args) > 0 {
			if err := json.Unmarshal(args, &list); err != nil {
				return encodeReply(nil, &callError{Code: CodeBadArguments, Message: "channel arguments must be a JSON array"})
			}
		}
		result, err := c.bus.InvokeRaw(context.Background(), name, list)
		if err != nil {
			var re *bridge.RemoteError
			if errors.As(err, &re) {
				return encodeReply(nil, &callError{Code: CodeRemote, Message: re.Message})
			}
			return encodeReply(nil, err)
		}
		return encodeReply(result, nil)
	}
	m, ok := c.methodTable[name]
	if !ok {
		return encodeReply(nil, &callError{Code: CodeUnknownMethod, Message: name})
	}
	if len(args) == 0 {
		args = []byte("{}")
	}
	result, err := m(context.Background(), args)
	return encodeReply(result, err)
}

// NextEvent waits up to timeout for the next event and returns it as JSON
// ({"type":"...","data":...}), or nil when none arrived in time.
func (c *Core) NextEvent(timeout time.Duration) []byte {
	if timeout <= 0 {
		select {
		case ev := <-c.events:
			return ev
		default:
			return nil
		}
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case ev := <-c.events:
		return ev
	case <-t.C:
		return nil
	}
}

func (c *Core) emit(kind string, data any) {
	raw, err := json.Marshal(struct {
		Type string `json:"type"`
		Data any    `json:"data,omitempty"`
	}{kind, data})
	if err != nil {
		return
	}
	// A front end that stops draining must not stall the core: drop the
	// oldest event to make room, since status events supersede each other.
	for {
		select {
		case c.events <- raw:
			return
		default:
			select {
			case <-c.events:
			default:
			}
		}
	}
}

// emitReliable queues an event that must not be dropped (a host call: a
// lost "hide the window" is a bug, unlike a superseded status). It blocks
// while the queue is full rather than discarding the oldest event.
func (c *Core) emitReliable(kind string, data any) {
	raw, err := json.Marshal(struct {
		Type string `json:"type"`
		Data any    `json:"data,omitempty"`
	}{kind, data})
	if err != nil {
		return
	}
	c.events <- raw
}

func encodeReply(result any, err error) []byte {
	var r reply
	if err == nil {
		r = reply{OK: true, Result: result}
	} else {
		r = reply{Error: classify(err)}
	}
	out, mErr := json.Marshal(r)
	if mErr != nil {
		out, _ = json.Marshal(reply{Error: &callError{Code: CodeInternal, Message: mErr.Error()}})
	}
	return out
}

func classify(err error) *callError {
	var ce *callError
	if errors.As(err, &ce) {
		return ce
	}
	var he *DaemonHTTPError
	var re *DaemonRequestError
	switch {
	case errors.Is(err, ErrTransportExhausted):
		return &callError{Code: CodeTransportsFailed, Message: err.Error()}
	case errors.Is(err, ErrHostOffline):
		return &callError{Code: CodeHostOffline, Message: err.Error()}
	case errors.Is(err, ErrTokenPermission):
		return &callError{Code: CodeTokenPermission, Message: err.Error()}
	case errors.Is(err, ErrDaemonUnauthorized), errors.Is(err, ErrNoDaemonToken):
		return &callError{Code: CodeDaemonAuth, Message: err.Error()}
	case errors.As(err, &he):
		return &callError{Code: CodeDaemonRefused, Message: err.Error()}
	case errors.As(err, &re):
		return &callError{Code: CodeDaemonTimeout, Message: err.Error()}
	case isConnRefused(err):
		return &callError{Code: CodeDaemonUnavailable, Message: err.Error()}
	}
	return &callError{Code: CodeInternal, Message: err.Error()}
}

func decodeArgs(raw json.RawMessage, into any) error {
	if err := json.Unmarshal(raw, into); err != nil {
		return &callError{Code: CodeBadArguments, Message: err.Error()}
	}
	return nil
}
