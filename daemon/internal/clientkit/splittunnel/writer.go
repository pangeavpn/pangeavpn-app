package splittunnel

import (
	"errors"
	"sync"
)

// ErrUnsupported is SplitTunnelUnsupportedError: the service has no
// split-tunnel endpoint (an older daemon).
var ErrUnsupported = errors.New("split tunnelling is not supported by this PangeaVPN service")

// Backend reaches the daemon's /split-tunnel endpoint. A nil config or
// result with a nil error means the service does not support it.
type Backend interface {
	Get() (*Config, error)
	// Set posts body; current fills the fields a POST reply leaves out.
	Set(body WriteBody, current Config) (*Result, error)
}

// Outcome is a write's settled result: Result, or Err when it failed.
type Outcome struct {
	Result Result
	Err    error
}

// Writer is the one writer: each change re-reads the daemon's config and
// posts it back in order, so overlapping edits can't undo each other and a
// failed read writes nothing. Each method takes its place in line when
// called, in call order, and returns a channel that delivers the outcome
// once the change has been written (TS: the returned promise).
type Writer struct {
	backend  Backend
	platform string
	protect  func() []string

	mu    sync.Mutex
	chain chan struct{} // closed when the last queued change has settled
}

// NewWriter makes the writer for platform (Node's name for the OS); protect
// names the rules that must never bypass, read on every write.
func NewWriter(backend Backend, platform string, protect func() []string) *Writer {
	settled := make(chan struct{})
	close(settled)
	return &Writer{backend: backend, platform: platform, protect: protect, chain: settled}
}

// draft is the part of the config a change decides.
type draft struct {
	enabled bool
	apps    []string
	cidrs   []string
}

// serial runs op after every change queued before it has settled, failed
// or not.
func (w *Writer) serial(op func() (Result, error)) <-chan Outcome {
	out := make(chan Outcome, 1)
	w.mu.Lock()
	previous := w.chain
	settled := make(chan struct{})
	w.chain = settled
	w.mu.Unlock()
	go func() {
		<-previous
		result, err := op()
		close(settled)
		out <- Outcome{Result: result, Err: err}
	}()
	return out
}

func (w *Writer) update(change func(current Config) draft, cidrTokens []string) (Result, error) {
	current, err := w.backend.Get()
	if err != nil {
		return Result{}, err
	}
	if current == nil {
		return Result{}, ErrUnsupported
	}
	next := change(*current)
	body := WriteBody{
		Enabled: next.enabled,
		Apps:    next.apps,
		Cidrs:   next.cidrs,
		Protect: w.protect(),
	}
	reply, err := w.backend.Set(body, *current)
	if err != nil {
		return Result{}, err
	}
	if reply == nil {
		return Result{}, ErrUnsupported
	}
	if reply.OK {
		return *reply, nil
	}
	invalid := make([]Invalid, len(reply.Invalid))
	for i, item := range reply.Invalid {
		list := body.Cidrs
		if item.Field == "apps" {
			list = body.Apps
		} else if cidrTokens != nil {
			list = cidrTokens
		}
		invalid[i] = item
		if item.Index >= 0 && item.Index < len(list) {
			value := list[item.Index]
			invalid[i].Value = &value
		}
	}
	return Result{OK: false, Invalid: invalid}, nil
}

// SetEnabled turns split tunnelling on or off.
func (w *Writer) SetEnabled(enabled bool) <-chan Outcome {
	return w.serial(func() (Result, error) {
		return w.update(func(current Config) draft {
			return draft{enabled: enabled, apps: current.Apps, cidrs: current.Cidrs}
		}, nil)
	})
}

// SetApp excludes rule from the tunnel, or puts it back.
func (w *Writer) SetApp(rule string, excluded bool) <-chan Outcome {
	return w.serial(func() (Result, error) {
		return w.update(func(current Config) draft {
			return draft{enabled: current.Enabled, apps: WithAppChange(current.Apps, rule, excluded, w.platform), cidrs: current.Cidrs}
		}, nil)
	})
}

// SetCidrs replaces the excluded ranges with those in text. Text with an
// invalid token settles at once and never reaches the daemon.
func (w *Writer) SetCidrs(text string) <-chan Outcome {
	parsed := ParseCidrText(text)
	if len(parsed.Invalid) > 0 {
		out := make(chan Outcome, 1)
		out <- Outcome{Result: Result{OK: false, Invalid: parsed.Invalid}}
		return out
	}
	return w.serial(func() (Result, error) {
		return w.update(func(current Config) draft {
			return draft{enabled: current.Enabled, apps: current.Apps, cidrs: parsed.Cidrs}
		}, parsed.Tokens)
	})
}
