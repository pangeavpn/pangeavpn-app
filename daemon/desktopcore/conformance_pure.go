package desktopcore

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// pureFunctions are the ported synchronous functions the conformance
// adapters call as "<module>.<export>" with positional JS arguments.
var pureFunctions = map[string]func(args []any) any{
	"ipLiteral.isIPv4Literal": func(a []any) any { return clientkit.IsIPv4Literal(str(a, 0)) },
	"ipLiteral.isIPv6Literal": func(a []any) any { return clientkit.IsIPv6Literal(str(a, 0)) },
	"ipLiteral.isIpLiteral":   func(a []any) any { return clientkit.IsIPLiteral(str(a, 0)) },

	"mtu.constants": func([]any) any {
		return map[string]int{"MTU_MIN": clientkit.MTUMin, "MTU_MAX": clientkit.MTUMax, "MTU_DEFAULT": clientkit.MTUDefault}
	},
	"mtu.normalizeMtu": func(a []any) any {
		if mtu, ok := clientkit.NormalizeMTU(arg(a, 0)); ok {
			return mtu
		}
		return nil
	},
	"mtu.normalizeMtuOrDefault": func(a []any) any { return clientkit.NormalizeMTUOrDefault(arg(a, 0)) },

	"dns.normalizeCustomDns": func(a []any) any {
		if servers, ok := clientkit.NormalizeCustomDNS(arg(a, 0)); ok {
			return servers
		}
		return nil
	},
	"dns.resolveWireGuardDns": func(a []any) any {
		var custom []string
		if list, ok := arg(a, 1).([]any); ok {
			custom = []string{}
			for _, v := range list {
				s, _ := v.(string)
				custom = append(custom, s)
			}
		}
		return clientkit.ResolveWireGuardDNS(str(a, 0), custom)
	},
}

func arg(a []any, i int) any {
	if i < len(a) {
		return a[i]
	}
	return clientkit.Undefined
}

func str(a []any, i int) string {
	s, _ := arg(a, i).(string)
	return s
}

func callPure(op string, raw json.RawMessage) (any, bool, error) {
	fn, ok := pureFunctions[op]
	if !ok {
		return nil, false, nil
	}
	var wire []json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, true, fmt.Errorf("%s: arguments must be an array: %w", op, err)
	}
	args := make([]any, len(wire))
	for i, w := range wire {
		v, err := decodeJS(w)
		if err != nil {
			return nil, true, err
		}
		args[i] = v
	}
	return fn(args), true, nil
}

// decodeJS reads a value the adapter encoded with goBridge.ts toWire: plain
// JSON, plus {"$js": "undefined"|"NaN"|"Infinity"|"-Infinity"} for what
// JSON cannot carry.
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
