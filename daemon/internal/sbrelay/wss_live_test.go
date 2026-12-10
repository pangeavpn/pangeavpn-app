//go:build wss_live && with_utls

package sbrelay

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// liveWSSProfiles reads a deployed node's wss block from the environment, one profile per
// name in WSS_SNI (comma-separated), so every name the node serves is dialled.
func liveWSSProfiles(t *testing.T) []state.WSSProfile {
	t.Helper()
	port, _ := strconv.Atoi(os.Getenv("WSS_PORT"))
	node, uuid, path := os.Getenv("WSS_NODE"), os.Getenv("WSS_UUID"), os.Getenv("WSS_PATH")
	if node == "" || port == 0 || uuid == "" || path == "" || os.Getenv("WSS_SNI") == "" {
		t.Skip("set WSS_NODE, WSS_PORT, WSS_SNI, WSS_UUID, WSS_PATH (WSS_UA optional)")
	}
	var out []state.WSSProfile
	for _, name := range strings.Split(os.Getenv("WSS_SNI"), ",") {
		out = append(out, state.WSSProfile{RemoteHost: node, RemotePort: port, UUID: uuid, ServerName: strings.TrimSpace(name), Path: path, UserAgent: os.Getenv("WSS_UA")})
	}
	return out
}

// The node takes the upgrade under each of its names and keeps the VMess session open
// after a WireGuard-sized datagram.
func TestLiveWSSNodeCarriesASession(t *testing.T) {
	for _, profile := range liveWSSProfiles(t) {
		t.Run(profile.ServerName, func(t *testing.T) {
			m := NewWSS(state.NewLogStore(200))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := m.Start(ctx, profile); err != nil {
				t.Fatalf("Start: %v", err)
			}
			defer m.Stop(context.Background())
			sock, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: m.BoundLocalPort()})
			if err != nil {
				t.Fatal(err)
			}
			defer sock.Close()
			if _, err := sock.Write(make([]byte, 148)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(3 * time.Second)
			if !m.Status().Running {
				t.Fatal("the node closed the session")
			}
		})
	}
}
