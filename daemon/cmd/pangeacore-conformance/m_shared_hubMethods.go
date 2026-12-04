package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// src/shared/hubMethods.ts -> daemon/internal/clientkit/hub/methods.go
func init() {
	registerPure("shared/hubMethods.constants", func([]any) (any, error) {
		return map[string]any{
			"HUB_METHOD_ORDER":    hub.HubMethodOrder(),
			"DEFAULT_HUB_METHODS": hub.DefaultHubMethods,
			"HUB_METHODS_REV":     hub.HubMethodsRev,
		}, nil
	})
	registerPure("shared/hubMethods.isHubMethod", func(a []any) (any, error) {
		return hub.IsHubMethod(arg(a, 0)), nil
	})
	registerPure("shared/hubMethods.enabledHubMethods", func(a []any) (any, error) {
		var methods hub.HubMethods
		if err := decodeInto(a, 0, &methods); err != nil {
			return nil, err
		}
		return hub.EnabledHubMethods(methods), nil
	})
	registerPure("shared/hubMethods.applyHubMethod", func(a []any) (any, error) {
		var current hub.HubMethods
		if err := decodeInto(a, 0, &current); err != nil {
			return nil, err
		}
		enabled, _ := arg(a, 2).(bool)
		methods, applied := hub.ApplyHubMethod(current, hub.HubMethod(str(a, 1)), enabled)
		return map[string]any{"methods": methods, "applied": applied}, nil
	})
	registerPure("shared/hubMethods.normalizeHubMethods", func(a []any) (any, error) {
		return hub.NormalizeHubMethods(arg(a, 0)), nil
	})
	registerPure("shared/hubMethods.persistableHubMethods", func(a []any) (any, error) {
		var methods hub.HubMethods
		if err := decodeInto(a, 0, &methods); err != nil {
			return nil, err
		}
		return hub.PersistableHubMethods(methods), nil
	})
}
