package desktopcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Conformance serves the Electron app's unchanged test files against this
// package: apps/desktop/conformance swaps each ported TS module for an
// adapter that forwards here (via daemon/cmd/pangeacore-conformance). It is
// test plumbing, not part of the app's API.
type Conformance struct {
	mu      sync.Mutex
	clients map[int]*conformanceClient
	cancels map[int]context.CancelFunc
}

type conformanceClient struct {
	mu     sync.Mutex
	tokens []string
	roots  string
	client *DaemonClient
}

// ConformanceRequest is one line from the adapter.
type ConformanceRequest struct {
	ID   int             `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

// ConformanceError carries enough for the adapter to rethrow the TS error
// class the old test expects.
type ConformanceError struct {
	Kind    string `json:"kind"` // transport_exhausted, host_offline, http, timeout, cancelled, other
	Status  int    `json:"status,omitempty"`
	Body    string `json:"body,omitempty"`
	Message string `json:"message"`
}

// ConformanceReply is one line back.
type ConformanceReply struct {
	ID     int               `json:"id"`
	Result any               `json:"result"`
	Error  *ConformanceError `json:"error,omitempty"`
}

// NewConformance makes an empty session.
func NewConformance() *Conformance {
	return &Conformance{clients: map[int]*conformanceClient{}, cancels: map[int]context.CancelFunc{}}
}

// Handle runs one request. It may block for the request's duration.
func (s *Conformance) Handle(req ConformanceRequest) ConformanceReply {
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
		return ConformanceReply{ID: req.ID, Result: true}
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancels[req.ID] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.cancels, req.ID)
		s.mu.Unlock()
		cancel()
	}()

	result, err := s.dispatch(ctx, req)
	if err != nil {
		return ConformanceReply{ID: req.ID, Error: conformanceError(err)}
	}
	return ConformanceReply{ID: req.ID, Result: result}
}

func (s *Conformance) dispatch(ctx context.Context, req ConformanceRequest) (any, error) {
	if result, ok, err := callPure(req.Op, req.Args); ok {
		return result, err
	}
	switch req.Op {
	case "daemonTokenPaths.daemonTokenCandidatePaths":
		var a struct {
			Platform       string `json:"platform"`
			TokenPath      string `json:"tokenPath"`
			UserAppDataDir string `json:"userAppDataDir"`
		}
		if err := json.Unmarshal(req.Args, &a); err != nil {
			return nil, err
		}
		return TokenCandidatePaths(nodePlatformToGOOS(a.Platform), a.TokenPath, a.UserAppDataDir), nil
	case "daemonClient":
		return s.daemonClient(ctx, req.Args)
	}
	return nil, fmt.Errorf("unknown conformance op %q", req.Op)
}

func (s *Conformance) daemonClient(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		ClientID                int             `json:"clientId"`
		BaseURL                 string          `json:"baseUrl"`
		Tokens                  []string        `json:"tokens"`
		SignRequests            *bool           `json:"signRequests"`
		DefaultRequestTimeoutMs int             `json:"defaultRequestTimeoutMs"`
		UserRoots               string          `json:"userRoots"`
		Method                  string          `json:"method"`
		Params                  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}

	// One Go client per TS instance, so connection reuse (or its absence)
	// shows up across calls exactly as it would in the app.
	s.mu.Lock()
	cc := s.clients[a.ClientID]
	if cc == nil {
		cc = &conformanceClient{}
		cc.client = NewDaemonClient(a.BaseURL,
			func(context.Context) ([]string, error) {
				cc.mu.Lock()
				defer cc.mu.Unlock()
				return cc.tokens, nil
			},
			DaemonClientOptions{
				DefaultRequestTimeout: time.Duration(a.DefaultRequestTimeoutMs) * time.Millisecond,
				SignRequests:          a.SignRequests,
				UserRoots: func() string {
					cc.mu.Lock()
					defer cc.mu.Unlock()
					return cc.roots
				},
			})
		s.clients[a.ClientID] = cc
	}
	s.mu.Unlock()
	cc.mu.Lock()
	cc.tokens, cc.roots = a.Tokens, a.UserRoots
	cc.mu.Unlock()

	var p struct {
		ProfileID string `json:"profileId"`
		ConnectOptions
		DisconnectOptions
	}
	if len(a.Params) > 0 {
		if err := json.Unmarshal(a.Params, &p); err != nil {
			return nil, err
		}
	}
	c := cc.client
	switch a.Method {
	case "getStatus":
		var out json.RawMessage
		err := c.request(ctx, "GET", "/status", nil, 0, &out)
		return out, err
	case "connect":
		return c.Connect(ctx, p.ProfileID, p.ConnectOptions)
	case "switch":
		return c.Switch(ctx, p.ProfileID, p.ConnectOptions)
	case "disconnect":
		return c.Disconnect(ctx, p.DisconnectOptions)
	case "ping":
		return c.Ping(ctx), nil
	}
	return nil, fmt.Errorf("daemonClient.%s is not ported", a.Method)
}

func conformanceError(err error) *ConformanceError {
	var he *DaemonHTTPError
	var re *DaemonRequestError
	switch {
	case errors.Is(err, ErrTransportExhausted):
		return &ConformanceError{Kind: "transport_exhausted", Message: err.Error()}
	case errors.Is(err, ErrHostOffline):
		return &ConformanceError{Kind: "host_offline", Message: err.Error()}
	case errors.As(err, &he):
		return &ConformanceError{Kind: "http", Status: he.Status, Body: he.Body, Message: err.Error()}
	case errors.As(err, &re) && re.Cancelled:
		return &ConformanceError{Kind: "cancelled", Message: err.Error()}
	case errors.As(err, &re):
		return &ConformanceError{Kind: "timeout", Message: err.Error()}
	}
	return &ConformanceError{Kind: "other", Message: err.Error()}
}

func nodePlatformToGOOS(p string) string {
	if p == "win32" {
		return "windows"
	}
	return p
}
