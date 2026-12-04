package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// src/shared/tectonicProfile.ts -> daemon/internal/clientkit/profile/tectonic.go
func init() {
	registerPure("shared/tectonicProfile.splitNode", func(a []any) (any, error) {
		return profile.SplitNode(str(a, 0)), nil
	})
	registerPure("shared/tectonicProfile.buildTectonicProfile", func(a []any) (any, error) {
		var tectonic profile.TectonicHubBlock
		if err := decodeInto(a, 0, &tectonic); err != nil {
			return nil, err
		}
		if block := profile.BuildTectonicProfile(tectonic, str(a, 1)); block != nil {
			return block, nil
		}
		return clientkit.Undefined, nil
	})
	registerPure("shared/tectonicProfile.tectonicNodeHost", func(a []any) (any, error) {
		block, err := tectonicBlockArg(a)
		if err != nil {
			return nil, err
		}
		if host, ok := profile.TectonicNodeHost(block); ok {
			return host, nil
		}
		return clientkit.Undefined, nil
	})
	registerPure("shared/tectonicProfile.tectonicNodeHosts", func(a []any) (any, error) {
		block, err := tectonicBlockArg(a)
		if err != nil {
			return nil, err
		}
		return profile.TectonicNodeHosts(block), nil
	})
}

// tectonicBlockArg is argument 0 as a profile block, nil for undefined.
func tectonicBlockArg(a []any) (*profile.TectonicProfileBlock, error) {
	if _, isObject := arg(a, 0).(map[string]any); !isObject {
		return nil, nil
	}
	block := &profile.TectonicProfileBlock{}
	return block, decodeInto(a, 0, block)
}
