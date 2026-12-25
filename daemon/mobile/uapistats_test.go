package mobile

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"net"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"
)

func TestParseTunnelStatsSumsPeersAndKeepsTheNewestHandshake(t *testing.T) {
	tests := []struct {
		name          string
		uapi          string
		rx, tx, shake int64
	}{
		{"two peers", strings.Join([]string{
			"private_key=aa", "public_key=bb", "last_handshake_time_sec=100", "rx_bytes=1", "tx_bytes=3",
			"public_key=cc", "last_handshake_time_sec=250", "rx_bytes=2", "tx_bytes=4", "errno=0", "",
		}, "\n"), 3, 7, 250},
		{"empty", "", 0, 0, 0},
		{"garbage values", "rx_bytes=x\ntx_bytes=-5\nlast_handshake_time_sec=\nrx_bytes=9\nnoequals", 9, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rx, tx, shake := parseTunnelStats(tt.uapi)
			if rx != tt.rx || tx != tt.tx || shake != tt.shake {
				t.Fatalf("got (%d, %d, %d), want (%d, %d, %d)", rx, tx, shake, tt.rx, tt.tx, tt.shake)
			}
		})
	}
}

func TestBuildUAPIAddsThePresharedKeyAfterThePeer(t *testing.T) {
	psk := bytes.Repeat([]byte{0xab}, 32)
	lines := strings.Split(buildUAPI([]byte{1}, []byte{2}, psk, 4242, datagramKeepalive), "\n")

	peer, keyed := -1, -1
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "public_key="):
			peer = i
		case strings.HasPrefix(line, "preshared_key="):
			keyed = i
			if hex := strings.TrimPrefix(line, "preshared_key="); hex != strings.Repeat("ab", 32) {
				t.Fatalf("got preshared_key=%s, want 64 hex chars of the key", hex)
			}
		}
	}
	if peer < 0 || keyed != peer+1 {
		t.Fatalf("preshared_key at line %d, want directly after public_key at %d:\n%s", keyed, peer, strings.Join(lines, "\n"))
	}
}

func TestBuildUAPIOmitsThePresharedKeyWhenUnkeyed(t *testing.T) {
	for name, psk := range map[string][]byte{"nil": nil, "wrong size": {1, 2, 3}} {
		t.Run(name, func(t *testing.T) {
			if uapi := buildUAPI([]byte{1}, []byte{2}, psk, 4242, datagramKeepalive); strings.Contains(uapi, "preshared_key") {
				t.Fatalf("unkeyed config carries a pre-shared key:\n%s", uapi)
			}
		})
	}
}

// One device carries each transport in turn. The next one's handshake goes out
// at once, not when WireGuard would have retried the last one's.
func TestBuildUAPIHandshakesAtOnceOverTheNextTransport(t *testing.T) {
	key := func() *ecdh.PrivateKey {
		k, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("generate key: %v", err)
		}
		return k
	}
	ours, node := key(), key()
	dev := device.NewDevice(tuntest.NewChannelTUN().TUN(), conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	defer dev.Close()
	if err := dev.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	for _, name := range []string{"first", "next"} {
		relay, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer relay.Close()
		uapi := buildUAPI(ours.Bytes(), node.PublicKey().Bytes(), nil, relay.LocalAddr().(*net.UDPAddr).Port, datagramKeepalive)
		if err := dev.IpcSet(uapi); err != nil {
			t.Fatalf("IpcSet: %v", err)
		}
		_ = relay.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 2048)
		n, _, err := relay.ReadFromUDP(buf)
		if err != nil || n != device.MessageInitiationSize || buf[0] != device.MessageInitiationType {
			t.Fatalf("over the %s transport: %d bytes (%v), want a handshake initiation", name, n, err)
		}
	}
}

func TestPeerKeysListsEveryPeerButNotThePrivateKey(t *testing.T) {
	uapi := "private_key=aa\npublic_key=bb\nrx_bytes=1\npublic_key=cc\npublic_key=\nerrno=0\n"
	got := peerKeys(uapi)
	if strings.Join(got, ",") != "bb,cc" {
		t.Fatalf("peerKeys = %v, want [bb cc]", got)
	}
}
