//go:build darwin || linux || windows

package wg

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/conn/bindtest"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// tcpSYN is a SYN whose only option is mss, with a valid checksum.
func tcpSYN(src, dst netip.Addr, mss uint16) []byte {
	tcp := make([]byte, 24)
	binary.BigEndian.PutUint16(tcp[0:], 50000)
	binary.BigEndian.PutUint16(tcp[2:], 443)
	tcp[12], tcp[13] = 6<<4, 0x02
	tcp[20], tcp[21] = 2, 4
	binary.BigEndian.PutUint16(tcp[22:], mss)
	binary.BigEndian.PutUint16(tcp[16:], ^tcpSum(src, dst, tcp))
	var ip []byte
	if src.Is4() {
		ip = make([]byte, 20)
		ip[0], ip[8], ip[9] = 0x45, 64, 6
		binary.BigEndian.PutUint16(ip[2:], uint16(len(ip)+len(tcp)))
		copy(ip[12:], src.AsSlice())
		copy(ip[16:], dst.AsSlice())
	} else {
		ip = make([]byte, 40)
		ip[0], ip[6], ip[7] = 0x60, 6, 64
		binary.BigEndian.PutUint16(ip[4:], uint16(len(tcp)))
		copy(ip[8:], src.AsSlice())
		copy(ip[24:], dst.AsSlice())
	}
	return append(ip, tcp...)
}

// tcpSum is the ones' complement sum over the pseudo-header and tcp: 0xffff once its checksum is in.
func tcpSum(src, dst netip.Addr, tcp []byte) uint16 {
	all := append(append(src.AsSlice(), dst.AsSlice()...), 0, 6, byte(len(tcp)>>8), byte(len(tcp)))
	all = append(all, tcp...)
	var sum uint32
	for i := 0; i < len(all); i += 2 {
		sum += uint32(all[i])<<8 | uint32(all[i+1])
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return uint16(sum)
}

// newClampedPair connects a device made by m, over near, to a bare one over far.
func newClampedPair(t *testing.T, m *wireGuardGoManager, near, far tun.Device) tun.Device {
	t.Helper()
	binds := bindtest.NewChannelBinds()
	prev := newDeviceBind
	newDeviceBind = func(string) conn.Bind { return binds[0] }
	t.Cleanup(func() { newDeviceBind = prev })

	var keys [2]*ecdh.PrivateKey
	for i := range keys {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		keys[i] = key
	}
	config := func(own, peer *ecdh.PrivateKey, port string) string {
		return "[Interface]\nPrivateKey = " + base64.StdEncoding.EncodeToString(own.Bytes()) + "\n\n[Peer]\nPublicKey = " + base64.StdEncoding.EncodeToString(peer.PublicKey().Bytes()) +
			"\nEndpoint = 127.0.0.1:" + port + "\nAllowedIPs = 0.0.0.0/0\n"
	}
	// The daemon's config keeps IPv4 alone; the clamp must hold for IPv6 too.
	allowIPv6 := func(dev *device.Device, peer *ecdh.PrivateKey) {
		if err := dev.IpcSet(fmt.Sprintf("public_key=%x\nupdate_only=true\nallowed_ip=::/0\n", peer.PublicKey().Bytes())); err != nil {
			t.Fatal(err)
		}
	}
	dev, tunDev, err := m.createInProcessDeviceWithFactory("pangea0", 1380, config(keys[0], keys[1], "1"),
		func(string, int) (tun.Device, error) { return near, nil }, TunnelInfo{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Close)
	allowIPv6(dev, keys[1])

	farDev := device.NewDevice(far, binds[1], device.NewLogger(device.LogLevelSilent, ""))
	t.Cleanup(farDev.Close)
	uapi, err := wgConfigToUAPI(config(keys[1], keys[0], "2"))
	if err != nil {
		t.Fatal(err)
	}
	if err := farDev.IpcSet(uapi); err != nil {
		t.Fatal(err)
	}
	allowIPv6(farDev, keys[0])
	if err := farDev.Up(); err != nil {
		t.Fatal(err)
	}
	return tunDev
}

func carry(t *testing.T, from, to *tuntest.ChannelTUN, pkt []byte) []byte {
	t.Helper()
	timeout := time.After(10 * time.Second)
	select {
	case from.Outbound <- bytes.Clone(pkt):
	case <-timeout:
		t.Fatal("the device took no packet")
	}
	select {
	case got := <-to.Inbound:
		return got
	case <-timeout:
		t.Fatal("the packet did not cross the tunnel")
	}
	return nil
}

// The clamp follows SetClampMTU on a device that is already up, in both directions, and is
// gone again once the next transport needs none.
func TestSetClampMTU_RewritesTheLiveTunnelsSYNsBothWays(t *testing.T) {
	near, far := tuntest.NewChannelTUN(), tuntest.NewChannelTUN()
	m := newWireGuardGoManager(state.NewLogStore(64))
	newClampedPair(t, m, near.TUN(), far.TUN())

	host4, web4 := netip.MustParseAddr("10.7.0.2"), netip.MustParseAddr("192.0.2.80")
	host6, web6 := netip.MustParseAddr("fd00::2"), netip.MustParseAddr("2001:db8::80")
	for _, step := range []struct{ clamp, mss4, mss6 int }{{0, 1340, 1320}, {1136, 1096, 1076}, {0, 1340, 1320}, {1136, 1096, 1076}} {
		m.SetClampMTU(step.clamp)
		for _, flow := range []struct {
			name      string
			from, to  *tuntest.ChannelTUN
			src, dst  netip.Addr
			sent, got int
		}{
			{"IPv4 out", near, far, host4, web4, 1340, step.mss4},
			{"IPv4 in", far, near, web4, host4, 1340, step.mss4},
			{"IPv6 out", near, far, host6, web6, 1320, step.mss6},
			{"IPv6 in", far, near, web6, host6, 1320, step.mss6},
		} {
			pkt := carry(t, flow.from, flow.to, tcpSYN(flow.src, flow.dst, uint16(flow.sent)))
			tcp := pkt[len(pkt)-24:]
			if got := int(binary.BigEndian.Uint16(tcp[22:])); got != flow.got {
				t.Fatalf("clamp %d, %s: MSS = %d, want %d", step.clamp, flow.name, got, flow.got)
			}
			if tcpSum(flow.src, flow.dst, tcp) != 0xffff {
				t.Fatalf("clamp %d, %s: the TCP checksum does not verify", step.clamp, flow.name)
			}
		}
	}

	// A SYN whose option runs past its header crosses as it came.
	broken := tcpSYN(host4, web4, 1340)
	broken[len(broken)-3] = 40
	if got := carry(t, near, far, broken); !bytes.Equal(got, broken) {
		t.Fatalf("a malformed SYN was changed on the way:\n got %x\nwant %x", got, broken)
	}
}

type fakeAdapterTun struct {
	tun.Device
	forced []int
}

func (f *fakeAdapterTun) ForceMTU(mtu int) { f.forced = append(f.forced, mtu) }
func (f *fakeAdapterTun) LUID() uint64     { return 0xfeed }

// The session's device must still answer ForceMTU and LUID: without the first every resize
// recreates the adapter, without the second the kill switch permits an adapter by name.
func TestSetClampMTU_KeepsTheAdaptersOwnCalls(t *testing.T) {
	adapter := &fakeAdapterTun{Device: tuntest.NewChannelTUN().TUN()}
	m := newWireGuardGoManager(state.NewLogStore(64))
	m.SetClampMTU(1136)
	session := newClampedPair(t, m, adapter, tuntest.NewChannelTUN().TUN())
	got, ok := session.(interface {
		ForceMTU(int)
		LUID() uint64
	})
	if !ok {
		t.Fatalf("the session's %T hides ForceMTU or LUID", session)
	}
	got.ForceMTU(1280)
	if len(adapter.forced) != 1 || adapter.forced[0] != 1280 || got.LUID() != 0xfeed {
		t.Fatalf("adapter saw ForceMTU %v, LUID %#x", adapter.forced, got.LUID())
	}
}

// The daemon reaches it through an optional-interface assertion on what NewManager returns.
func TestNewManager_OffersTheTCPClamp(t *testing.T) {
	m := NewManager(state.NewLogStore(8))
	if _, ok := m.(interface{ SetClampMTU(int) }); !ok {
		t.Fatalf("%T has no SetClampMTU", m)
	}
}
