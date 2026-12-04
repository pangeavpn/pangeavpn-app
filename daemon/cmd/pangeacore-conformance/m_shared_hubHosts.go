package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// src/shared/hubHosts.ts -> daemon/internal/clientkit/hub/hosts.go
func init() {
	registerPure("shared/hubHosts.constants", func([]any) (any, error) {
		return map[string]string{"HUB_HOSTNAME": hub.HubHostname, "HUB_MIRROR_HOSTNAME": hub.HubMirrorHostname}, nil
	})
	registerPure("shared/hubHosts.normalHubHosts", func([]any) (any, error) {
		return hub.NormalHubHosts(), nil
	})
}
