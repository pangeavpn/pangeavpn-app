//go:build !linux

package splittunnel

import "golang.zx2c4.com/wireguard/tun"

// hostTTL is unknown here: whether guests behind this machine's NAT keep their source port is untested.
func hostTTL() uint8 { return 0 }

func tunIndex(tun.Device) int { return 0 }
