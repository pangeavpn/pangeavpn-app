package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"

// src/main/hubProbePath.ts -> daemon/desktopcore/api/path.go
func init() {
	registerPure("main/hubProbePath.describeHubProbePath", func(a []any) (any, error) {
		var path struct {
			Kind   string `json:"kind"`
			IP     string `json:"ip"`
			Method string `json:"method"`
			Node   string `json:"node"`
			Host   string `json:"host"`
		}
		if err := decodeInto(a, 0, &path); err != nil {
			return nil, err
		}
		return api.DescribeHubProbePath(api.HubProbePath{
			Kind: path.Kind, IP: path.IP, Method: path.Method, Node: path.Node, Host: path.Host,
		}), nil
	})
}
