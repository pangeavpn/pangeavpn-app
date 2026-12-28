//go:build windows && (amd64 || arm64)

package platform

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A closed port's reset or "port unreachable" comes from the real address, and no ALE filter sees it.
func TestWindowsLockKeepsClosedPortsQuiet(t *testing.T) {
	h := newWindowsSplitHarness(t)
	quiet := func() (n int) {
		for _, f := range h.bfe.withPrefix("PangeaVPN No ") {
			n++
			c := f.conditions[0]
			if c.field != cFWPM_CONDITION_FLAGS || c.match != cFWP_MATCH_FLAGS_NONE_SET || c.value != uint64(cFWP_CONDITION_FLAG_IS_LOOPBACK) {
				t.Errorf("%q also silences this machine's own programs: %+v", f.name, c)
			}
			if f.action != cFWP_ACTION_CALLOUT_TERMINATING && f.action != cFWP_ACTION_BLOCK {
				t.Errorf("%q does not drop: action %#x", f.name, f.action)
			}
		}
		return n
	}
	h.arm([]string{"203.0.113.7"}, false)
	if n := quiet(); n != 5 {
		t.Errorf("%d filters, want one per layer", n)
	}
	h.arm([]string{"203.0.113.8"}, true)
	if n := quiet(); n != 5 {
		t.Errorf("%d filters after a re-arm, want 5 still", n)
	}
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := quiet(); n != 0 {
		t.Errorf("Clear left %d behind", n)
	}
}

func TestWindowsLockHoldsWithoutTheQuietFilters(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.bfe.failAdd = func(name string) bool { return strings.HasPrefix(name, "PangeaVPN No ") }
	h.arm([]string{"203.0.113.7"}, false)
	if !h.ks.Active() || h.bfe.byKey(pangeaBlockAllOutboundV4FilterKey) == nil {
		t.Error("the lock is not on")
	}
}

// refusal is what a program on this machine hears from a closed port on loopback.
func refusal(t *testing.T, network, addr string) error {
	t.Helper()
	if network == "tcp" {
		conn, err := net.DialTimeout(network, addr, 5*time.Second)
		if err == nil {
			conn.Close()
		}
		return err
	}
	conn, err := net.Dial(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, err := conn.(*net.UDPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	const sioUDPConnReset = 0x9800000C // Go turns this off, and with it the news of a "port unreachable"
	on, n := uint32(1), uint32(0)
	ctlErr := raw.Control(func(fd uintptr) {
		err = windows.WSAIoctl(windows.Handle(fd), sioUDPConnReset, (*byte)(unsafe.Pointer(&on)), 4, nil, 0, &n, nil, 0)
	})
	if err := errors.Join(ctlErr, err); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("x")); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = conn.Read(make([]byte, 1))
	return err
}

// The real BFE must take these filters, and local programs must still be refused, not left waiting.
func TestLiveWFPLoopbackStillRefuses(t *testing.T) {
	requireLive(t)
	isolateStateDir(t)
	check := func(state string) {
		t.Helper()
		for _, d := range []struct {
			network, addr string
			want          error
		}{
			{"tcp", "127.0.0.1:9", windows.WSAECONNREFUSED}, {"tcp", "[::1]:9", windows.WSAECONNREFUSED},
			{"udp", "127.0.0.1:9", windows.WSAECONNRESET}, {"udp", "[::1]:9", windows.WSAECONNRESET},
		} {
			if err := refusal(t, d.network, d.addr); !errors.Is(err, d.want) {
				t.Errorf("%s: %s to %s: %v, want a refusal", state, d.network, d.addr, err)
			}
		}
	}
	check("no lock")

	warn := KillSwitchWarnf
	defer func() { KillSwitchWarnf = warn }()
	KillSwitchWarnf = func(format string, args ...any) { t.Errorf("warned: "+format, args...) }
	ks := NewKillSwitch()
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Errorf("clear: %v", err)
		}
	}()
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	check("locked")
}

// Every filter of the lock itself must be there after a restart of Windows, and while it starts.
// The list that netsh prints leaves out the blocks, so ask the engine.
func TestLiveWFPLockOutlivesARestart(t *testing.T) {
	requireLive(t)
	isolateStateDir(t)
	ks := NewKillSwitch()
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Errorf("clear: %v", err)
		}
	}()
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	engine, err := wfpOpen()
	if err != nil {
		t.Fatal(err)
	}
	defer engine.close()
	for name, flag := range map[string]wtFwpmFilterFlags{"lasting": cFWPM_FILTER_FLAG_PERSISTENT, "boot-time": cFWPM_FILTER_FLAG_BOOTTIME} {
		ids, err := engine.sublayerFilterIds(pangeaVPNSublayerKey, func(f *wtFwpmFilter0) bool { return f.flags&flag != 0 })
		if want := len(persistentLockFilters) + 1; err != nil || len(ids) != want { // and the one for guests
			t.Errorf("%d %s filters (%v), want %d", len(ids), name, err, want)
		}
	}
}
