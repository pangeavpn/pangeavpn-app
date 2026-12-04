package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
)

// src/main/loopbackCallback.ts -> daemon/desktopcore/app/loopbackcallback.go
//
// The server runs in Go (net/http on 127.0.0.1:0); the test's HTTP client
// talks to it directly. Each wait is a session object keyed by the
// adapter's id: start listens, code waits for the callback, close cancels.
func init() {
	registerPure("main/loopbackCallback.constants", func([]any) (any, error) {
		return map[string]any{"DEFAULT_LOOPBACK_TEXT": app.DefaultLoopbackText}, nil
	})
	registerOp("main/loopbackCallback.start", func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			ID        int                   `json:"id"`
			State     string                `json:"state"`
			TimeoutMs json.RawMessage       `json:"timeoutMs"`
			Text      *app.LoopbackPageText `json:"text"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		timeout, err := decodeJS(a.TimeoutMs)
		if err != nil {
			return nil, err
		}
		cb, err := app.StartLoopbackCallback(app.LoopbackOptions{State: a.State, TimeoutMs: jsToNumber(timeout), Text: a.Text})
		if err != nil {
			return nil, err
		}
		loopbackHolderFor(s, a.ID).set(cb)
		return map[string]int{"port": cb.Port}, nil
	})
	registerOp("main/loopbackCallback.code", func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		cb, err := loopbackFor(s, raw)
		if err != nil {
			return nil, err
		}
		code, err := cb.Code(ctx)
		if reason, ok := app.IsLoopbackClosed(err); ok {
			return nil, &ErrorReply{Kind: "LoopbackClosedError", Message: err.Error(), Fields: map[string]any{"reason": reason}}
		}
		return code, err
	})
	registerOp("main/loopbackCallback.close", func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		cb, err := loopbackFor(s, raw)
		if err != nil {
			return nil, err
		}
		cb.Close()
		return true, nil
	})
}

type loopbackHolder struct {
	mu sync.Mutex
	cb *app.LoopbackCallback
}

func (h *loopbackHolder) set(cb *app.LoopbackCallback) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cb = cb
}

func loopbackHolderFor(s *Session, id int) *loopbackHolder {
	return s.Object(fmt.Sprintf("main/loopbackCallback/%d", id), func() any { return &loopbackHolder{} }).(*loopbackHolder)
}

func loopbackFor(s *Session, raw json.RawMessage) (*app.LoopbackCallback, error) {
	var a struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	h := loopbackHolderFor(s, a.ID)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cb == nil {
		return nil, fmt.Errorf("loopbackCallback: no wait %d", a.ID)
	}
	return h.cb, nil
}
