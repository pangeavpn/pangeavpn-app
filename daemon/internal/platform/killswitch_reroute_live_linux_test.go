//go:build linux

package platform

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// rerouteHost makes this scratch netns a host with a card, a tunnel that has the internet, and two
// containers on a bridge.
func rerouteHost(t *testing.T) {
	t.Helper()
	add := func(name, addr string) {
		mustRun(t, "ip", "link", "add", name, "type", "dummy")
		t.Cleanup(func() { _ = exec.Command("ip", "link", "del", name).Run() })
		mustRun(t, "ip", "addr", "add", addr, "dev", name)
		mustRun(t, "ip", "link", "set", name, "up")
	}
	mustRun(t, "ip", "link", "set", "lo", "up")
	add("kscard0", "192.168.50.2/24")
	add("kstun0", "10.10.0.2/32")
	mustRun(t, "ip", "route", "add", "default", "via", "192.168.50.1")
	for _, half := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		mustRun(t, "ip", "route", "add", half, "dev", "kstun0")
	}
	for _, dst := range []string{"203.0.113.5/32", "192.0.2.40/32"} {
		mustRun(t, "ip", "route", "add", dst, "via", "192.168.50.1")
	}
	mustRun(t, "ip", "rule", "add", "fwmark", "0x77", "lookup", "77")
	t.Cleanup(func() { _ = exec.Command("ip", "rule", "del", "fwmark", "0x77").Run() })
	mustRun(t, "ip", "route", "add", "default", "via", "192.168.50.1", "table", "77")

	mustRun(t, "ip", "link", "add", "ksbr0", "type", "bridge")
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", "ksbr0").Run() })
	mustRun(t, "ip", "addr", "add", "172.17.0.1/24", "dev", "ksbr0")
	mustRun(t, "ip", "link", "set", "ksbr0", "up")
	for ns, addr := range map[string]string{"ksbox1": "172.17.0.2/24", "ksbox2": "172.17.0.3/24"} {
		mustRun(t, "ip", "netns", "add", ns)
		t.Cleanup(func() { _ = exec.Command("ip", "netns", "del", ns).Run() })
		mustRun(t, "ip", "link", "add", "v"+ns, "type", "veth", "peer", "name", "eth0", "netns", ns)
		mustRun(t, "ip", "link", "set", "v"+ns, "master", "ksbr0", "up")
		mustRun(t, "ip", "-n", ns, "addr", "add", addr, "dev", "eth0")
		mustRun(t, "ip", "-n", ns, "link", "set", "eth0", "up")
	}
}

// Another program's rules, each of which has the kernel route a packet again after it was let into
// the tunnel or the loopback: DNS turned to the router, an app marked out of the VPN, a local port
// that leads elsewhere, and a container's published port.
const rerouteRules = `table ip ksreroute {
  chain redirect_out {
    type nat hook output priority -100;
    udp dport 53 dnat to 192.168.50.1
    ip daddr 192.168.50.2 udp dport 4000 dnat to 192.0.2.40:4001
    ip daddr 192.168.50.2 udp dport 8080 dnat to 172.17.0.2:80
  }
  chain mark_out {
    type route hook output priority mangle;
    udp dport 7777 meta mark set 0x77
  }
}
`

// sendFrom sends one datagram as a transparent proxy does, from an address that isn't ours.
func sendFrom(t *testing.T, src, dst string) {
	t.Helper()
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) { serr = syscall.SetsockoptInt(int(fd), syscall.SOL_IP, syscall.IP_TRANSPARENT, 1) }); err != nil {
			return err
		}
		return serr
	}}
	conn, err := lc.ListenPacket(context.Background(), "udp4", src+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	addr, err := net.ResolveUDPAddr("udp4", dst)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.WriteTo([]byte("x"), addr)
}

// The output hook sees a packet before other programs' NAT rules and marks have had their effect on
// its route. Judged there alone, it passes as bound for the tunnel and leaves by the card.
func TestLiveNFTJudgesAReroutedPacketByWhereItReallyGoes(t *testing.T) {
	requireScratchNetns(t)
	ctx := context.Background()
	if !hasNFT(ctx) {
		t.Skip("no nft")
	}
	rerouteHost(t)
	load := exec.Command("nft", "-f", "-")
	load.Stdin = strings.NewReader(rerouteRules)
	if out, err := load.CombinedOutput(); err != nil {
		t.Fatalf("load the other program's rules: %v (%s)", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("nft", "delete", "table", "ip", "ksreroute").Run() })

	// left reports by which interface send's packets went, of those named.
	left := func(send func(), ifaces ...string) string {
		before := map[string]int{}
		for _, iface := range ifaces {
			before[iface] = sentBy(t, iface)
		}
		send()
		var out []string
		for _, iface := range ifaces {
			if sentBy(t, iface) > before[iface] {
				out = append(out, iface)
			}
		}
		return strings.Join(out, " ")
	}
	udp := func(dst string, mark int) func() { return func() { _ = sendUDP(t, dst, mark) } }

	leaks := map[string]func(){
		"DNS that a NAT rule turns to the router":            udp("1.1.1.1:53", 0),
		"an app that another program marks out of the VPN":   udp("198.51.100.7:7777", 0),
		"the same from a transparent proxy":                  func() { sendFrom(t, "198.51.100.99", "198.51.100.7:7777") },
		"a local port that a NAT rule leads to the internet": udp("192.168.50.2:4000", 0),
	}
	_ = removeNFTRules(ctx)
	for what, send := range leaks {
		if got := left(send, "kscard0"); got == "" {
			t.Fatalf("%s: doesn't leave by the card without the lock either; the test would prove nothing", what)
		}
	}

	t.Cleanup(func() { _ = removeNFTRules(context.Background()) })
	const edge = "104.21.24.200"
	mustRun(t, "ip", "route", "add", edge+"/32", "via", "192.168.50.1")
	for _, allowLAN := range []bool{true, false} {
		r := ksRules{EndpointIPs: []string{"203.0.113.5"}, Tunnel: "kstun0", AllowLAN: allowLAN, Bridges: listBridges(), Split: splitPermits{Egress: true, DaemonIPs: []string{edge}}}
		if err := applyNFTRules(ctx, r); err != nil {
			t.Fatal(err)
		}
		for what, send := range leaks {
			if got := left(send, "kscard0"); got != "" {
				t.Errorf("Allow LAN %t: %s left by the card", allowLAN, what)
			}
		}
		for what, pass := range map[string]struct {
			send func()
			by   string
		}{
			"an app through the tunnel":              {udp("198.51.100.7:443", 0), "kstun0"},
			"the tunnel's own packets to the server": {udp("203.0.113.5:51820", 0), "kscard0"},
			"the daemon's marked socket":             {udp(edge+":443", 0x100ca6c), "kscard0"},
			"a container's published port":           {udp("192.168.50.2:8080", 0), "ksbr0"},
		} {
			if got := left(pass.send, pass.by); got != pass.by {
				t.Errorf("Allow LAN %t: %s no longer passes", allowLAN, what)
			}
		}
		if got := left(udp("192.168.50.9:80", 0), "kscard0"); (got != "") != allowLAN {
			t.Errorf("Allow LAN %t: a LAN device was reached by %q", allowLAN, got)
		}
		// Docker loads br_netfilter, which shows frames between containers to this lock too.
		if bridged, _ := os.ReadFile("/proc/sys/net/bridge/bridge-nf-call-iptables"); strings.TrimSpace(string(bridged)) != "1" {
			t.Log("no br_netfilter here: frames between containers don't meet the lock")
		}
		if !pingOnce("ksbox1", "172.17.0.3") && !pingOnce("ksbox1", "172.17.0.3") {
			t.Errorf("Allow LAN %t: containers can't reach each other", allowLAN)
		}
	}
}
