//go:build darwin

package platform

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun"
)

// liveUtun is a real utun whose packets the test reads and writes itself.
type liveUtun struct {
	name string
	dev  tun.Device
	seen chan []byte
}

func newLiveUtun(t *testing.T, addrs ...string) *liveUtun {
	t.Helper()
	dev, err := tun.CreateTUN("utun", 1380)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dev.Close() })
	name, err := dev.Name()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		args := []string{name, "inet", addr, addr, "netmask", "255.255.255.255", "up"}
		if strings.Contains(addr, ":") {
			args = []string{name, "inet6", addr, "prefixlen", "128", "up"}
		}
		liveRun(t, "/sbin/ifconfig", args...)
	}
	u := &liveUtun{name: name, dev: dev, seen: make(chan []byte, 256)}
	go func() {
		for {
			bufs, sizes := [][]byte{make([]byte, 4096)}, make([]int, 1)
			if _, err := dev.Read(bufs, sizes, 4); err != nil {
				return
			}
			select {
			case u.seen <- bufs[0][4 : 4+sizes[0]]:
			default:
			}
		}
	}()
	return u
}

func liveRun(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v (%s)", name, args, err, out)
	}
}

// arrival sends to dst until a packet for it comes out of u, and returns that packet.
func (u *liveUtun) arrival(conn net.Conn, dst string, within time.Duration) []byte {
	for len(u.seen) > 0 {
		<-u.seen
	}
	timeout := time.After(within)
	for {
		_, _ = conn.Write([]byte("x"))
		select {
		case packet := <-u.seen:
			if _, to := packetEnds(packet); to == dst {
				return packet
			}
		case <-time.After(100 * time.Millisecond):
		case <-timeout:
			return nil
		}
	}
}

// packetEnds reads both "address:port" ends off a UDP or TCP packet, empty off any other.
func packetEnds(packet []byte) (src, dst string) {
	switch {
	case len(packet) >= 28 && packet[0]>>4 == 4 && (packet[9] == unix.IPPROTO_UDP || packet[9] == unix.IPPROTO_TCP):
		ports := packet[int(packet[0]&0xf)*4:]
		if len(ports) < 8 {
			return "", ""
		}
		return netip.AddrPortFrom(netip.AddrFrom4([4]byte(packet[12:16])), binary.BigEndian.Uint16(ports)).String(),
			netip.AddrPortFrom(netip.AddrFrom4([4]byte(packet[16:20])), binary.BigEndian.Uint16(ports[2:])).String()
	case len(packet) >= 48 && packet[0]>>4 == 6 && packet[6] == unix.IPPROTO_UDP:
		return netip.AddrPortFrom(netip.AddrFrom16([16]byte(packet[8:24])), binary.BigEndian.Uint16(packet[40:])).String(),
			netip.AddrPortFrom(netip.AddrFrom16([16]byte(packet[24:40])), binary.BigEndian.Uint16(packet[42:])).String()
	}
	return "", ""
}

// udpReply answers an IPv4 UDP packet with body. The UDP checksum is left out, as IPv4 allows.
func udpReply(packet []byte, body string) []byte {
	ihl := int(packet[0]&0xf) * 4
	out := make([]byte, 28+len(body))
	out[0], out[8], out[9] = 0x45, 64, unix.IPPROTO_UDP
	binary.BigEndian.PutUint16(out[2:], uint16(len(out)))
	copy(out[12:16], packet[16:20])
	copy(out[16:20], packet[12:16])
	copy(out[20:22], packet[ihl+2:ihl+4])
	copy(out[22:24], packet[ihl:ihl+2])
	binary.BigEndian.PutUint16(out[24:], uint16(8+len(body)))
	copy(out[28:], body)
	binary.BigEndian.PutUint16(out[10:], inetChecksum(out[:20]))
	return out
}

// tcpData is what an IPv4 TCP packet carries.
func tcpData(packet []byte) []byte {
	in := packet[int(packet[0]&0xf)*4 : binary.BigEndian.Uint16(packet[2:])]
	return in[int(in[12]>>4)*4:]
}

// tcpAnswer accepts an IPv4 SYN, and acknowledges any other TCP packet.
func tcpAnswer(packet []byte) []byte {
	in := packet[int(packet[0]&0xf)*4:]
	seq, next, flags := uint32(0), binary.BigEndian.Uint32(in[4:])+1, byte(0x12)
	if in[13]&0x02 == 0 {
		seq, next, flags = binary.BigEndian.Uint32(in[8:]), next-1+uint32(len(tcpData(packet))), 0x10
	}
	out := make([]byte, 40)
	out[0], out[8], out[9] = 0x45, 64, unix.IPPROTO_TCP
	binary.BigEndian.PutUint16(out[2:], uint16(len(out)))
	copy(out[12:16], packet[16:20])
	copy(out[16:20], packet[12:16])
	copy(out[20:22], in[2:4])
	copy(out[22:24], in[:2])
	binary.BigEndian.PutUint32(out[24:], seq)
	binary.BigEndian.PutUint32(out[28:], next)
	out[32], out[33], out[34] = 5<<4, flags, 0xff
	pseudo := append(append([]byte{}, out[12:20]...), 0, unix.IPPROTO_TCP, 0, 20)
	binary.BigEndian.PutUint16(out[36:], inetChecksum(append(pseudo, out[20:]...)))
	binary.BigEndian.PutUint16(out[10:], inetChecksum(out[:20]))
	return out
}

func inetChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return ^uint16(sum)
}

func (u *liveUtun) send(t *testing.T, packet []byte) {
	t.Helper()
	if _, err := u.dev.Write([][]byte{append(make([]byte, 4), packet...)}, 4); err != nil {
		t.Fatal(err)
	}
}

// connect opens a TCP connection to dst that has to come out of u, whose other end accepts it.
func (u *liveUtun) connect(t *testing.T, d net.Dialer, dst string) net.Conn {
	t.Helper()
	for len(u.seen) > 0 {
		<-u.seen
	}
	d.Timeout = 3 * time.Second
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for timeout := time.After(d.Timeout); ; {
			select {
			case packet := <-u.seen:
				if _, to := packetEnds(packet); to == dst {
					_, _ = u.dev.Write([][]byte{append(make([]byte, 4), tcpAnswer(packet)...)}, 4)
					return
				}
			case <-timeout:
				return
			}
		}
	}()
	conn, err := d.Dial("tcp4", dst)
	<-accepted
	if err != nil {
		t.Fatalf("a TCP connection to %s: %v", dst, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// carries reports whether what is written to an open TCP connection comes out of u.
func (u *liveUtun) carries(t *testing.T, conn net.Conn, within time.Duration) bool {
	t.Helper()
	for len(u.seen) > 0 {
		<-u.seen
	}
	timeout := time.After(within)
	for {
		_, _ = conn.Write([]byte("x"))
		select {
		case packet := <-u.seen:
			if _, dst := packetEnds(packet); dst == conn.RemoteAddr().String() && len(tcpData(packet)) > 0 {
				u.send(t, tcpAnswer(packet))
				return true
			}
		case <-time.After(200 * time.Millisecond):
		case <-timeout:
			return false
		}
	}
}

// liveLock arms the real lock on tunnel, with cleanup.
func liveLock(t *testing.T, tunnel string, allowLAN bool) *darwinKillSwitch {
	t.Helper()
	isolateStateDir(t)
	ks := &darwinKillSwitch{}
	t.Cleanup(func() {
		if err := ks.Clear(context.Background()); err != nil {
			t.Errorf("clear: %v", err)
		}
		for _, anchor := range []string{pfAnchorName + "/" + pfTailscaleAnchor, pfAnchorName + "/" + pfSteerAnchor, pfTranslationAnchor} {
			for _, what := range []string{"rules", "nat"} {
				if left := regexp.MustCompile(`(?m)^(pass|block|nat|scrub).*`).FindString(pfctlStdout(anchor, what)); left != "" {
					t.Errorf("%s still holds %q", anchor, left)
				}
			}
		}
	})
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, allowLAN, false); err != nil {
		t.Fatal(err)
	}
	if err := ks.Update(t.Context(), TunnelRef{Name: tunnel}); err != nil {
		t.Fatal(err)
	}
	return ks
}

func pfctlStdout(anchor, what string) string {
	out, _ := exec.Command("/sbin/pfctl", "-a", anchor, "-s", what).Output()
	return string(out)
}

func requireLivePF(t *testing.T) {
	t.Helper()
	if os.Getenv("PANGEA_LIVE_LOCK") != "1" {
		t.Skip("set PANGEA_LIVE_LOCK=1 on a disposable machine")
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	if running, _ := FindTailscale(); running {
		t.Skip("Tailscale itself is running here")
	}
}

// Real pf must let tailnet and private destinations into Tailscale's interface and nothing else,
// though it holds the best route, as under a Tailscale exit node.
func TestLivePFTailscaleInterfaceCarriesOnlyTheTailnet(t *testing.T) {
	requireLivePF(t)
	ours := newLiveUtun(t, "10.99.0.2")
	ts := newLiveUtun(t, "100.101.102.103", "fd7a:115c:a1e0::1")
	if _, got := FindTailscale(); got != ts.name {
		t.Fatalf("Tailscale's interface is %s, found %q", ts.name, got)
	}
	allowed := []string{"100.100.100.100:53", "100.64.0.9:443", "10.201.2.3:443", "172.29.0.9:443", "192.168.199.9:443", "[fd7a:115c:a1e0::2]:443"}
	blocked := []string{"9.9.9.9:443", "9.9.9.9:53", "203.0.113.5:443", "[2606:4700::1111]:443"}
	arrives := func(dst string, within time.Duration) bool {
		conn, err := net.Dial("udp", dst)
		if err != nil {
			return false
		}
		defer conn.Close()
		return ts.arrival(conn, dst, within) != nil
	}
	for _, dst := range append(allowed, blocked...) {
		host := netip.MustParseAddrPort(dst).Addr()
		family := "-inet"
		if host.Is6() {
			family = "-inet6"
		}
		liveRun(t, "/sbin/route", "-n", "add", family, "-host", host.String(), "-interface", ts.name)
		if !arrives(dst, 10*time.Second) {
			t.Fatalf("%s does not reach the interface even without a lock", dst)
		}
	}
	liveLock(t, ours.name, false)
	for _, dst := range allowed {
		if !arrives(dst, 3*time.Second) {
			t.Errorf("%s blocked on Tailscale's interface", dst)
		}
	}
	for _, dst := range blocked {
		if arrives(dst, time.Second) {
			t.Errorf("%s left through Tailscale's interface", dst)
		}
	}
}

// A program has to get a result for an IPv6 packet that the lock stops: macOS up to version 15 leaves
// it with a senseless one when a block rule does that, and Go programs crash.
func TestLivePFBlockedIPv6GivesTheSenderAResult(t *testing.T) {
	requireLivePF(t)
	ours, other := newLiveUtun(t, "10.99.0.2"), newLiveUtun(t, "2001:db8:77::1")
	const host = "2001:db8:77::5"
	liveRun(t, "/sbin/route", "-n", "add", "-inet6", "-host", host, "-interface", other.name)
	conn, err := net.Dial("udp6", "["+host+"]:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if other.arrival(conn, "["+host+"]:443", 10*time.Second) == nil {
		t.Fatal("nothing gets through even without a lock")
	}
	payload := make([]byte, 1200) // more than any file descriptor's number, which is what an Apple chip returns
	write := func() (n int, err error) {
		raw, rawErr := conn.(*net.UDPConn).SyscallConn()
		if rawErr != nil {
			t.Fatal(rawErr)
		}
		if ctlErr := raw.Control(func(fd uintptr) { n, err = unix.Write(int(fd), payload) }); ctlErr != nil {
			t.Fatal(ctlErr)
		}
		return n, err
	}
	liveLock(t, ours.name, false)
	time.Sleep(300 * time.Millisecond)
	for len(other.seen) > 0 {
		<-other.seen
	}
	for range 5 {
		if n, err := write(); n != len(payload) && err == nil {
			t.Fatalf("a write of %d bytes says it wrote %d", len(payload), n)
		}
	}
	// The same for a connection: one that seems to be there at once wins over IPv4.
	fd, err := unix.Socket(unix.AF_INET6, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	if err := unix.Connect(fd, &unix.SockaddrInet6{Port: 443, Addr: netip.MustParseAddr(host).As16()}); err == nil {
		t.Error("a blocked connection seems to have been made")
	} else {
		t.Logf("connect: %v", err)
	}
	select {
	case packet := <-other.seen:
		t.Errorf("a packet got out: % x", packet[:min(len(packet), 60)])
	case <-time.After(time.Second):
	}
}

// TestStandInForTailscaled is what fakeTailscaled runs, never a test of its own.
func TestStandInForTailscaled(t *testing.T) {
	if os.Getenv("PANGEA_STAND_IN") != "1" {
		t.Skip("a helper process")
	}
	time.Sleep(time.Minute)
}

// fakeTailscaled runs this test binary under tailscaled's name; stop ends it.
func fakeTailscaled(t *testing.T) (stop func()) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tailscaled")
	liveRun(t, "/bin/cp", self, path)
	cmd := exec.Command(path, "-test.run", "^TestStandInForTailscaled$")
	cmd.Env = append(os.Environ(), "PANGEA_STAND_IN=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop = sync.OnceFunc(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	t.Cleanup(stop)
	return stop
}

// scopedDefaultThere looks for the daemon's own copy of the default route.
func scopedDefaultThere(t *testing.T) bool {
	t.Helper()
	out, err := exec.Command("/usr/sbin/netstat", "-rnf", "inet").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) > 2 && f[0] == "default" && strings.Contains(f[2], "2") && strings.Contains(f[2], "I") {
			return true
		}
	}
	return false
}

// What Tailscale's sockets, tied to the physical interface, send to the internet must come out of
// our tunnel with its address and their own port, and the answer must get back to them, from before
// Tailscale has an address. Without it, and to private addresses, such sockets stay blocked.
func TestLivePFSteersTailscalesSocketsIntoTheTunnel(t *testing.T) {
	requireLivePF(t)
	route, err := exec.Command("/sbin/route", "-n", "get", "default").Output()
	nic := regexp.MustCompile(`interface: (\S+)`).FindSubmatch(route)
	if err != nil || nic == nil {
		t.Skipf("no default route here: %v", err)
	}
	iface, err := net.InterfaceByName(string(nic[1]))
	if err != nil {
		t.Fatal(err)
	}
	tied := net.Dialer{Timeout: 3 * time.Second, Control: func(_, _ string, c syscall.RawConn) error {
		var opt error
		err := c.Control(func(fd uintptr) {
			opt = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, iface.Index)
		})
		if err != nil {
			return err
		}
		return opt
	}}
	dial := func(dst string) net.Conn {
		t.Helper()
		conn, err := tied.Dial("udp4", dst)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}

	const peer, web, site = "203.0.113.5:41641", "203.0.113.6:443", "203.0.113.7:443"
	ours := newLiveUtun(t, "10.99.0.2")
	// As a connected tunnel has them: they hide the default route from a socket tied to another interface.
	for _, half := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		liveRun(t, "/sbin/route", "-n", "add", "-net", half, "-interface", ours.name)
		t.Cleanup(func() { _ = exec.Command("/sbin/route", "-n", "delete", "-net", half, "-interface", ours.name).Run() })
	}
	ks := liveLock(t, ours.name, false)
	if conn, err := tied.Dial("udp4", peer); err == nil {
		if ours.arrival(conn, peer, time.Second) != nil {
			t.Error("steered though there is no Tailscale")
		}
		_ = conn.Close()
	}
	app := ours.connect(t, net.Dialer{}, site)
	appGoesOn := func(when string) {
		t.Helper()
		if !ours.carries(t, app, 5*time.Second) {
			t.Errorf("%s, and an app's own connection through the VPN was cut", when)
		}
	}
	appGoesOn("it had just opened")
	stop := fakeTailscaled(t)
	ks.FollowTailscale()
	if want := (pfTailscale{Running: true, Tunnel: ours.name}); ks.tailscale != want {
		t.Fatalf("with tailscaled running the lock follows %+v, want %+v", ks.tailscale, want)
	}

	conn := dial(peer)
	packet := ours.arrival(conn, peer, 3*time.Second)
	if packet == nil {
		t.Fatalf("nothing from a socket tied to %s came out of the tunnel", iface.Name)
	}
	local := conn.LocalAddr().(*net.UDPAddr)
	want := netip.AddrPortFrom(netip.MustParseAddr("10.99.0.2"), uint16(local.Port)).String()
	if src, _ := packetEnds(packet); src != want {
		t.Errorf("came out as %s, want %s", src, want)
	}
	ours.send(t, udpReply(packet, "answer"))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	if n, err := conn.Read(buf); err != nil || string(buf[:n]) != "answer" {
		t.Errorf("the answer did not get back to the socket: %q %v", buf[:n], err)
	}

	if !ours.carries(t, ours.connect(t, tied, web), 3*time.Second) {
		t.Error("a TCP connection opened, but its data did not come out of the tunnel")
	}

	// The Mac loses an address, as on a change of network.
	const lost = "198.18.7.9"
	liveRun(t, "/sbin/ifconfig", iface.Name, "inet", lost, "netmask", "255.255.255.255", "alias")
	dropAddress := sync.OnceFunc(func() { _ = exec.Command("/sbin/ifconfig", iface.Name, "inet", lost, "-alias").Run() })
	t.Cleanup(dropAddress)
	ks.FollowTailscale()
	from := tied
	from.LocalAddr = &net.UDPAddr{IP: net.ParseIP(lost)}
	old, err := from.Dial("udp4", peer)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if ours.arrival(old, peer, 3*time.Second) == nil || !strings.Contains(pfStates(), lost) {
		t.Errorf("nothing was steered from %s, so losing it proves nothing:\n%s", lost, pfStates())
	}
	dropAddress()
	ks.FollowTailscale()
	if states := pfStates(); strings.Contains(states, lost) || !strings.Contains(states, peer) {
		t.Errorf("of the flows steered to %s only that from %s should have ended:\n%s", peer, lost, states)
	}
	appGoesOn("the Mac changed networks")

	if err := ks.Update(t.Context(), TunnelRef{Name: ours.name}); err != nil {
		t.Fatal(err)
	}
	if states := pfStates(); strings.Contains(states, peer) {
		t.Errorf("a flow with the address of a tunnel that was replaced goes on:\n%s", states)
	}
	appGoesOn("the tunnel was rebuilt")

	for _, dst := range []string{"192.168.199.9:443", "10.201.2.3:443", "224.0.0.251:5353"} {
		if ours.arrival(dial(dst), dst, time.Second) != nil {
			t.Errorf("%s was sent into the tunnel", dst)
		}
	}
	ts := newLiveUtun(t, "100.101.102.103", "fd7a:115c:a1e0::1")
	ks.FollowTailscale()
	if ks.tailscale.Interface != ts.name || ours.arrival(conn, peer, 3*time.Second) == nil {
		t.Errorf("the flow did not outlive Tailscale's sign-in; the lock follows %+v", ks.tailscale)
	}
	if !scopedDefaultThere(t) {
		t.Error("no default route of the daemon's own, so nothing above tested it")
	}
	stop()
	liveRun(t, "/sbin/ifconfig", ts.name, "down")
	ks.FollowTailscale()
	if ours.arrival(conn, peer, time.Second) != nil {
		t.Error("still steered after Tailscale went away")
	}
	if scopedDefaultThere(t) {
		t.Error("the daemon's own default route outlived Tailscale")
	}
	appGoesOn("Tailscale was quit")
	liveRun(t, "/sbin/pfctl", "-i", ours.name, "-F", "states")
	if ours.carries(t, app, 3*time.Second) {
		t.Error("the connection goes on without its state, so nothing above tested that it was left alone")
	}
}

func pfStates() string {
	out, _ := exec.Command("/sbin/pfctl", "-s", "states").Output()
	return string(out)
}
