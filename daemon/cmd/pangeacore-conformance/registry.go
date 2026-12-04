package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Each ported module registers its functions from an init() in its own
// m_<dir>_<module>.go file, so modules can be ported in parallel without
// touching a shared table.
//
// Pure functions are called as "<dir>/<module>.<export>" with positional
// JS arguments (see goBridge.ts goPure). Ops get the raw JSON arguments and
// the session, for stateful or asynchronous modules (see goCall).

// PureFunc is a synchronous ported function over decoded JS values.
type PureFunc func(args []any) (any, error)

// OpFunc is an asynchronous or stateful operation.
type OpFunc func(ctx context.Context, s *Session, args json.RawMessage) (any, error)

var (
	registryMu sync.Mutex
	pures      = map[string]PureFunc{}
	ops        = map[string]OpFunc{}
)

func registerPure(name string, fn PureFunc) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := pures[name]; dup {
		panic("duplicate conformance function " + name)
	}
	pures[name] = fn
}

func registerOp(name string, fn OpFunc) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := ops[name]; dup {
		panic("duplicate conformance op " + name)
	}
	ops[name] = fn
}

// arg returns argument i, or Undefined when the caller passed fewer.
func arg(a []any, i int) any {
	if i < len(a) {
		return a[i]
	}
	return clientkit.Undefined
}

// str returns argument i as a string, "" when it is not one.
func str(a []any, i int) string {
	s, _ := arg(a, i).(string)
	return s
}

// decodeInto re-encodes argument i as JSON and decodes it into out, for
// arguments with a known shape.
func decodeInto(a []any, i int, out any) error {
	raw, err := json.Marshal(stripUndefined(arg(a, i)))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func stripUndefined(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			if e != clientkit.Undefined {
				out[k] = stripUndefined(e)
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			if e == clientkit.Undefined {
				out[i] = nil
			} else {
				out[i] = stripUndefined(e)
			}
		}
		return out
	}
	if v == clientkit.Undefined {
		return nil
	}
	return v
}

func callPure(name string, raw json.RawMessage) (any, bool, error) {
	registryMu.Lock()
	fn, ok := pures[name]
	registryMu.Unlock()
	if !ok {
		return nil, false, nil
	}
	var wire []json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, true, fmt.Errorf("%s: arguments must be an array: %w", name, err)
	}
	args := make([]any, len(wire))
	for i, w := range wire {
		v, err := decodeJS(w)
		if err != nil {
			return nil, true, err
		}
		args[i] = v
	}
	result, err := fn(args)
	return encodeJS(result), true, err
}

// decodeJS reads a value goBridge.ts toWire encoded: plain JSON, plus
// {"$js": "undefined"|"NaN"|"Infinity"|"-Infinity"} for what JSON cannot carry.
func decodeJS(raw json.RawMessage) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return reviveJS(v), nil
}

func reviveJS(v any) any {
	switch t := v.(type) {
	case map[string]any:
		if tag, ok := t["$js"].(string); ok && len(t) == 1 {
			switch tag {
			case "undefined":
				return clientkit.Undefined
			case "NaN":
				return math.NaN()
			case "Infinity":
				return math.Inf(1)
			case "-Infinity":
				return math.Inf(-1)
			}
		}
		for k, e := range t {
			t[k] = reviveJS(e)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = reviveJS(e)
		}
		return t
	}
	return v
}

// encodeJS tags what JSON cannot carry on the way back, mirroring decodeJS.
func encodeJS(v any) any {
	switch t := v.(type) {
	case float64:
		switch {
		case math.IsNaN(t):
			return map[string]string{"$js": "NaN"}
		case math.IsInf(t, 1):
			return map[string]string{"$js": "Infinity"}
		case math.IsInf(t, -1):
			return map[string]string{"$js": "-Infinity"}
		}
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = encodeJS(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = encodeJS(e)
		}
		return out
	}
	if v == clientkit.Undefined {
		return map[string]string{"$js": "undefined"}
	}
	return v
}
