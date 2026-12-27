package platform

import (
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// tailscaleAdapterGUID is the one Tailscale gives its adapter on every machine.
var tailscaleAdapterGUID = windows.GUID{Data1: 0x37217669, Data2: 0x42da, Data3: 0x4657, Data4: [8]byte{0xa5, 0x5b, 0x0d, 0x99, 0x5d, 0x32, 0x82, 0x50}}

// TailscaleLUID finds the adapter of the user's own Tailscale app, 0 while there is none or it
// is down. The LUID changes when Tailscale's service recreates the adapter, so ask each time.
func TailscaleLUID() uint64 {
	luid, err := winipcfg.LUIDFromGUID(&tailscaleAdapterGUID)
	if err != nil {
		return 0
	}
	row, err := luid.Interface()
	if err != nil || row.OperStatus != winipcfg.IfOperStatusUp {
		return 0
	}
	return uint64(luid)
}
