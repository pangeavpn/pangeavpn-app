//go:build !linux

package splittunnel

// hostTTL is unknown here: whether guests behind this machine's NAT keep their source port is untested.
func hostTTL() uint8 { return 0 }
