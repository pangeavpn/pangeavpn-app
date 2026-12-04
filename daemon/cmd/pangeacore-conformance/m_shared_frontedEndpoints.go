package main

import (
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// src/shared/frontedEndpoints.ts -> daemon/internal/clientkit/hub/fronted.go
func init() {
	registerPure("shared/frontedEndpoints.constants", func([]any) (any, error) {
		return map[string]any{"DEFAULT_FRONTED_ENDPOINTS": hub.DefaultFrontedEndpoints()}, nil
	})
	registerPure("shared/frontedEndpoints.normalizeFrontedEndpoint", func(a []any) (any, error) {
		return hubNullableString(hub.NormalizeFrontedEndpoint(arg(a, 0))), nil
	})
	registerPure("shared/frontedEndpoints.isFrontedEndpoint", func(a []any) (any, error) {
		return hub.IsFrontedEndpoint(arg(a, 0)), nil
	})
	registerPure("shared/frontedEndpoints.restoreFrontedEndpoints", func(a []any) (any, error) {
		return hub.RestoreFrontedEndpoints(arg(a, 0)), nil
	})
	registerPure("shared/frontedEndpoints.seedFrontedEndpoints", func(a []any) (any, error) {
		return hub.SeedFrontedEndpoints(arg(a, 0)), nil
	})
	registerPure("shared/frontedEndpoints.mergeFrontedEndpoints", func(a []any) (any, error) {
		var current []string
		if err := decodeInto(a, 0, &current); err != nil {
			return nil, err
		}
		return hubNullableList(hub.MergeFrontedEndpoints(current, arg(a, 1))), nil
	})
	registerPure("shared/frontedEndpoints.promoteFrontedEndpoint", func(a []any) (any, error) {
		var list []string
		if err := decodeInto(a, 0, &list); err != nil {
			return nil, err
		}
		index, err := hubIntArg(a, 1)
		if err != nil {
			return nil, err
		}
		return hubNullableList(hub.PromoteFrontedEndpoint(list, index)), nil
	})
}

// hubNullableString maps Go's (value, ok) to a TS `string | null`.
func hubNullableString(s string, ok bool) any {
	if !ok {
		return nil
	}
	return s
}

// hubNullableList maps Go's (list, ok) to a TS `T[] | null`.
func hubNullableList[T any](list []T, ok bool) any {
	if !ok {
		return nil
	}
	return list
}

// hubIntArg reads argument i as a Go int. The Go API takes an int where the TS
// took a number, so a fractional index has no Go equivalent: refuse it rather
// than silently truncating.
func hubIntArg(a []any, i int) (int, error) {
	f, ok := arg(a, i).(float64)
	if !ok || f != float64(int(f)) {
		return 0, fmt.Errorf("argument %d must be an integer, got %v", i, arg(a, i))
	}
	return int(f), nil
}
