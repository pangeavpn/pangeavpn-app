package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

// Session is one adapter process's state: the Go objects standing in for
// TS instances (keyed by an id the adapter picks), and in-flight requests
// that an AbortSignal may cancel.
type Session struct {
	mu      sync.Mutex
	objects map[string]any
	cancels map[int]context.CancelFunc
}

// Request is one line from the adapter.
type Request struct {
	ID   int             `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

// ErrorReply carries enough for the adapter to rethrow the TS error class
// the old test expects. Kind is module-defined; "other" is a plain Error.
type ErrorReply struct {
	Kind    string         `json:"kind"`
	Status  int            `json:"status,omitempty"`
	Body    string         `json:"body,omitempty"`
	Message string         `json:"message"`
	Fields  map[string]any `json:"fields,omitempty"`
}

func (e *ErrorReply) Error() string { return e.Message }

// Reply is one line back. Result is always present on success, so a Go nil
// reaches JavaScript as null, not undefined.
type Reply struct {
	ID     int         `json:"id"`
	Result any         `json:"result"`
	Error  *ErrorReply `json:"error,omitempty"`
}

func newSession() *Session {
	return &Session{objects: map[string]any{}, cancels: map[int]context.CancelFunc{}}
}

// Object returns the stored object for key, creating it with make on first use.
func (s *Session) Object(key string, make func() any) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, ok := s.objects[key]; ok {
		return o
	}
	o := make()
	s.objects[key] = o
	return o
}

// Handle runs one request. It may block for the request's duration.
func (s *Session) Handle(req Request) Reply { return s.Admit(req)() }

// Admit takes a request in the order it was read and returns the work to
// run for it, which may block for the request's duration. What must not
// race is done here, before the next line is read: a request registers
// the context a cancel ends, and a cancel ends it. Run each on its own
// goroutine from the first, as they were, and a cancel that followed its
// request at once (controller.abort() on the line after the call) could
// be handled before the request had registered: it found nothing to
// cancel, and the request ran to its timeout.
func (s *Session) Admit(req Request) func() Reply {
	if req.Op == "cancel" {
		var args struct {
			Target int `json:"target"`
		}
		_ = json.Unmarshal(req.Args, &args)
		s.mu.Lock()
		if cancel := s.cancels[args.Target]; cancel != nil {
			cancel()
		}
		s.mu.Unlock()
		return func() Reply { return Reply{ID: req.ID, Result: true} }
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancels[req.ID] = cancel
	s.mu.Unlock()
	return func() Reply {
		defer func() {
			s.mu.Lock()
			delete(s.cancels, req.ID)
			s.mu.Unlock()
			cancel()
		}()

		result, err := s.dispatch(ctx, req)
		if err != nil {
			return Reply{ID: req.ID, Error: toErrorReply(err)}
		}
		return Reply{ID: req.ID, Result: result}
	}
}

func (s *Session) dispatch(ctx context.Context, req Request) (any, error) {
	if result, ok, err := callPure(req.Op, req.Args); ok {
		return result, err
	}
	registryMu.Lock()
	op, ok := ops[req.Op]
	registryMu.Unlock()
	if ok {
		return op(ctx, s, req.Args)
	}
	return nil, fmt.Errorf("unknown conformance op %q", req.Op)
}

func toErrorReply(err error) *ErrorReply {
	var er *ErrorReply
	if errors.As(err, &er) {
		return er
	}
	var he *desktopcore.DaemonHTTPError
	var re *desktopcore.DaemonRequestError
	switch {
	case errors.Is(err, desktopcore.ErrTransportExhausted):
		return &ErrorReply{Kind: "transport_exhausted", Message: err.Error()}
	case errors.Is(err, desktopcore.ErrHostOffline):
		return &ErrorReply{Kind: "host_offline", Message: err.Error()}
	case errors.As(err, &he):
		return &ErrorReply{Kind: "http", Status: he.Status, Body: he.Body, Message: err.Error()}
	case errors.As(err, &re) && re.Cancelled:
		return &ErrorReply{Kind: "cancelled", Message: err.Error()}
	case errors.As(err, &re):
		return &ErrorReply{Kind: "timeout", Message: err.Error()}
	}
	return &ErrorReply{Kind: "other", Message: err.Error()}
}
