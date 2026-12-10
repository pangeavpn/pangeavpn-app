package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/diagnosticsReport.ts -> daemon/desktopcore/diag/report.go

func init() {
	registerPure("main/diagnosticsReport.constants", func([]any) (any, error) {
		return map[string]int{"SECTION_MAX_BYTES": diag.SectionMaxBytes, "TOTAL_MAX_BYTES": diag.TotalMaxBytes}, nil
	})
	registerPure("main/diagnosticsReport.normalizeNote", func(a []any) (any, error) {
		note := ""
		switch v := arg(a, 0).(type) {
		case string:
			note = v
		case nil:
		default:
			if v != clientkit.Undefined {
				return nil, &ErrorReply{Kind: "type", Message: `(note ?? "").trim is not a function`}
			}
		}
		if n, ok := diag.NormalizeNote(note); ok {
			return n, nil
		}
		return clientkit.Undefined, nil
	})
	registerPure("main/diagnosticsReport.formatDaemonRing", func(a []any) (any, error) {
		var entries []diag.RingEntry
		if err := decodeInto(a, 0, &entries); err != nil {
			return nil, err
		}
		out, err := diag.FormatDaemonRing(entries)
		if err != nil {
			return nil, &ErrorReply{Kind: "range", Message: err.Error()}
		}
		return out, nil
	})
	registerCallbackOp("main/diagnosticsReport.collectDiagnostics", func(ctx context.Context, r *callbackRun, raw json.RawMessage) (any, error) {
		var a struct {
			AppVersion, Platform, Arch, OSRelease, LogDir, AppSupportDir, CrashDumpsDir, LogFileName string
			Note                                                                                     *string
			NowMs                                                                                    json.RawMessage
			Has                                                                                      map[string]bool
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		src := diag.Sources{
			AppVersion: a.AppVersion, Platform: a.Platform, Arch: a.Arch, OSRelease: a.OSRelease,
			LogDir: a.LogDir, AppSupportDir: a.AppSupportDir, CrashDumpsDir: a.CrashDumpsDir,
			LogFileName: a.LogFileName, Note: a.Note,
		}
		if len(a.NowMs) > 0 {
			v, err := decodeJS(a.NowMs)
			if err != nil {
				return nil, err
			}
			ms, _ := v.(float64)
			src.NowMs = &ms
		}
		entries := func(name string) func(context.Context) ([]diag.RingEntry, error) {
			return func(ctx context.Context) ([]diag.RingEntry, error) {
				v, err := r.Call(ctx, name, nil)
				if err != nil {
					return nil, err
				}
				var out []diag.RingEntry
				return out, json.Unmarshal(v, &out)
			}
		}
		text := func(name string) func(context.Context) (string, error) {
			return func(ctx context.Context) (string, error) {
				v, err := r.Call(ctx, name, nil)
				if err != nil {
					return "", err
				}
				var out string
				return out, json.Unmarshal(v, &out)
			}
		}
		if a.Has["daemonRing"] {
			src.DaemonRing = entries("daemonRing")
		}
		if a.Has["daemonFileLog"] {
			src.DaemonFileLog = entries("daemonFileLog")
		}
		if a.Has["daemonCrashLog"] {
			src.DaemonCrashLog = text("daemonCrashLog")
		}
		if a.Has["hostSnapshot"] {
			src.HostSnapshot = text("hostSnapshot")
		}
		if a.Has["networkSurvey"] {
			src.NetworkSurvey = text("networkSurvey")
		}
		if a.Has["daemonStatus"] {
			src.DaemonStatus = func(ctx context.Context) (any, error) {
				v, err := r.Call(ctx, "daemonStatus", nil)
				if err != nil {
					return nil, err
				}
				if isWireUndefined(v) {
					return clientkit.Undefined, nil
				}
				return v, nil
			}
		}
		payload, err := diag.CollectDiagnostics(ctx, src)
		if errors.Is(err, clientkit.ErrInvalidTimeValue) {
			return nil, &ErrorReply{Kind: "range", Message: err.Error()}
		}
		return payload, err
	})
}

// ---------------------------------------------------------------------------
// Callback runs: a ported function that takes callbacks (a fetch, a send, an
// attempt) runs here for real, and each call it makes to a callback becomes
// an event the adapter answers by running the test's own JS function. The
// adapter side is runWithCallbacks in adapters/main/diagnosticsReport.ts.
//
// Protocol, all on one op: {run, cmd:"start", ...args} starts the function;
// {run, cmd:"next"} waits for the next event ({type:"call", call, name,
// args}, {type:"abort", call} when the Go side's context for that call ends,
// {type:"done", result} or {type:"error", error}); {run, cmd:"reply", call,
// ok, value | error} answers a call.

type callbackEvent struct {
	Type   string      `json:"type"`
	Call   int         `json:"call,omitempty"`
	Name   string      `json:"name,omitempty"`
	Args   any         `json:"args,omitempty"`
	Result any         `json:"result,omitempty"`
	Error  *ErrorReply `json:"error,omitempty"`
}

// jsThrown is what an adapter callback threw. Ref lets the adapter rethrow
// the very object the test threw, so identity checks still hold.
type jsThrown struct {
	Ref     int    `json:"ref"`
	IsError bool   `json:"isError"`
	Message string `json:"message"`
	Text    string `json:"text"`
	Name    string `json:"name"`
	HasCode bool   `json:"hasCode"`
	Code    string `json:"code"`
}

// Error is `error instanceof Error ? error.message : String(error)`.
func (e *jsThrown) Error() string {
	if e.IsError {
		return e.Message
	}
	return e.Text
}

func (e *jsThrown) JSCode() (string, bool) { return e.Code, e.HasCode }

// JSIsError reports whether the thrown value was an Error object.
func (e *jsThrown) JSIsError() bool { return e.IsError }

type callbackReply struct {
	OK    bool            `json:"ok"`
	Value json.RawMessage `json:"value"`
	Error *jsThrown       `json:"error"`
}

type callbackRun struct {
	events  chan callbackEvent
	mu      sync.Mutex
	next    int
	replies map[int]chan callbackReply
}

func newCallbackRun() any {
	return &callbackRun{events: make(chan callbackEvent, 256), replies: map[int]chan callbackReply{}}
}

// Call runs the adapter's callback name with args and waits for its result.
// When ctx ends first the adapter is told to abort the call's AbortSignal,
// and the call still waits for the callback to settle, as an awaited JS
// promise does.
func (r *callbackRun) Call(ctx context.Context, name string, args any) (json.RawMessage, error) {
	r.mu.Lock()
	r.next++
	id := r.next
	ch := make(chan callbackReply, 1)
	r.replies[id] = ch
	r.mu.Unlock()
	r.events <- callbackEvent{Type: "call", Call: id, Name: name, Args: args}
	var rep callbackReply
	select {
	case rep = <-ch:
	case <-ctx.Done():
		r.events <- callbackEvent{Type: "abort", Call: id}
		rep = <-ch
	}
	if !rep.OK {
		if rep.Error == nil {
			rep.Error = &jsThrown{Text: "undefined"}
		}
		return nil, rep.Error
	}
	return rep.Value, nil
}

func (r *callbackRun) reply(id int, rep callbackReply) {
	r.mu.Lock()
	ch := r.replies[id]
	delete(r.replies, id)
	r.mu.Unlock()
	if ch != nil {
		ch <- rep
	}
}

func (r *callbackRun) finish(result any, err error) {
	if err == nil {
		r.events <- callbackEvent{Type: "done", Result: encodeJS(result)}
		return
	}
	var thrown *jsThrown
	if errors.As(err, &thrown) {
		r.events <- callbackEvent{Type: "error", Error: &ErrorReply{Kind: "thrown", Message: thrown.Error(), Fields: map[string]any{"ref": thrown.Ref}}}
		return
	}
	r.events <- callbackEvent{Type: "error", Error: toErrorReply(err)}
}

// registerCallbackOp registers op as a callback run of start.
func registerCallbackOp(op string, start func(ctx context.Context, r *callbackRun, raw json.RawMessage) (any, error)) {
	registerOp(op, func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		var head struct {
			Run   int             `json:"run"`
			Cmd   string          `json:"cmd"`
			Call  int             `json:"call"`
			OK    bool            `json:"ok"`
			Value json.RawMessage `json:"value"`
			Error *jsThrown       `json:"error"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return nil, err
		}
		r := s.Object(fmt.Sprintf("%s/run/%d", op, head.Run), newCallbackRun).(*callbackRun)
		switch head.Cmd {
		case "start":
			go func() {
				result, err := start(context.Background(), r, raw)
				r.finish(result, err)
			}()
			return true, nil
		case "next":
			select {
			case ev := <-r.events:
				return ev, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case "reply":
			r.reply(head.Call, callbackReply{OK: head.OK, Value: head.Value, Error: head.Error})
			return true, nil
		}
		return nil, fmt.Errorf("%s: unknown command %q", op, head.Cmd)
	})
}

// isWireUndefined reports whether raw is toWire's tag for undefined.
func isWireUndefined(raw json.RawMessage) bool {
	return bytes.Equal(bytes.Join(bytes.Fields(raw), nil), []byte(`{"$js":"undefined"}`)) || len(raw) == 0
}
