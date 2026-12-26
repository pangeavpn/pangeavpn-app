package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"slices"
	"sync"
	"sync/atomic"
)

// MaxConsecutiveBridgeErrors bounds a direction that is failing every datagram,
// so a genuinely dead socket still exits instead of spinning.
const MaxConsecutiveBridgeErrors = 32

// BridgeUDP relays WireGuard's loopback socket to a transport's packet conn as a
// single-flow NAT; failed deliveries are dropped since WireGuard retries.
//
// Any local process can write to the socket, so a new source takes over the
// replies only once the server answers its handshake: a forged initiation is
// relayed but never answered.
func BridgeUDP(ctx context.Context, local *net.UDPConn, remote net.PacketConn, remoteAddr net.Addr) error {
	errCh := make(chan error, 2)
	var peer atomic.Pointer[net.UDPAddr]
	var moving pendingPeers
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		buf := make([]byte, 65535)
		fails := 0
		for {
			n, addr, err := local.ReadFromUDP(buf)
			if err != nil {
				if IsBridgeShutdown(err) {
					errCh <- err
					return
				}
				fails++
				if fails > MaxConsecutiveBridgeErrors {
					errCh <- err
					return
				}
				continue
			}
			// Pin the peer to whoever spoke first; a later source is rejected
			// unless it opens with a fresh WireGuard initiation.
			if known := peer.Load(); known == nil {
				peer.Store(addr)
			} else if !sameUDPAddr(known, addr) {
				if !isWireGuardInitiation(buf[:n]) {
					continue
				}
				moving.add(binary.LittleEndian.Uint32(buf[4:8]), addr)
			}
			if _, err := remote.WriteTo(buf[:n], remoteAddr); err != nil {
				if IsBridgeShutdown(err) {
					errCh <- err
					return
				}
				fails++
				if fails > MaxConsecutiveBridgeErrors {
					errCh <- err
					return
				}
				continue
			}
			fails = 0
		}
	}()

	go func() {
		defer wg.Done()
		buf := make([]byte, 65535)
		fails := 0
		for {
			n, _, err := remote.ReadFrom(buf)
			if err != nil {
				if IsBridgeShutdown(err) {
					errCh <- err
					return
				}
				fails++
				if fails > MaxConsecutiveBridgeErrors {
					errCh <- err
					return
				}
				continue
			}
			dst := peer.Load()
			if index, cookie, ok := wireGuardAnswer(buf[:n]); ok {
				if addr := moving.answered(index, cookie); addr != nil {
					dst = addr
					if !cookie {
						peer.Store(addr)
					}
				}
			}
			if dst == nil {
				continue // no local client observed yet, drop
			}
			if _, err := local.WriteToUDP(buf[:n], dst); err != nil {
				if IsBridgeShutdown(err) {
					errCh <- err
					return
				}
				fails++
				if fails > MaxConsecutiveBridgeErrors {
					errCh <- err
					return
				}
				continue
			}
			fails = 0
		}
	}()

	var result error
	select {
	case <-ctx.Done():
		result = nil
	case err := <-errCh:
		if !IsBridgeShutdown(err) {
			result = err
		}
	}

	// Either exit path must close both sockets before returning: that is what
	// unblocks whichever direction's goroutine is still parked in a read.
	local.Close()
	remote.Close()
	wg.Wait()
	return result
}

// IsBridgeShutdown reports the errors that mean Stop happened, as opposed to a
// per-datagram delivery failure.
func IsBridgeShutdown(err error) bool {
	return errors.Is(err, net.ErrClosed) ||
		errors.Is(err, os.ErrClosed) ||
		errors.Is(err, context.Canceled)
}

// sameUDPAddr compares by IP and port only: Zone differs harmlessly across
// platforms for loopback traffic and would otherwise reject a valid peer.
func sameUDPAddr(a, b *net.UDPAddr) bool {
	return a.Port == b.Port && a.IP.Equal(b.IP)
}

// WireGuard message lengths: a handshake initiation (type 1), the response to
// it (type 2) and the cookie reply (type 3).
const (
	wireGuardInitiationLen = 148
	wireGuardResponseLen   = 92
	wireGuardCookieLen     = 64
)

// isWireGuardInitiation reports a handshake-initiation datagram: message type 1
// plus three zero reserved bytes.
func isWireGuardInitiation(pkt []byte) bool {
	return len(pkt) == wireGuardInitiationLen && pkt[0] == 1 && pkt[1] == 0 && pkt[2] == 0 && pkt[3] == 0
}

// wireGuardAnswer reads the initiation's sender index back out of a server's
// answer to it; cookie reports a cookie reply, which accepts no handshake.
func wireGuardAnswer(pkt []byte) (index uint32, cookie, ok bool) {
	switch {
	case len(pkt) == wireGuardResponseLen && pkt[0] == 2 && pkt[1] == 0 && pkt[2] == 0 && pkt[3] == 0:
		return binary.LittleEndian.Uint32(pkt[8:12]), false, true
	case len(pkt) == wireGuardCookieLen && pkt[0] == 3 && pkt[1] == 0 && pkt[2] == 0 && pkt[3] == 0:
		return binary.LittleEndian.Uint32(pkt[4:8]), true, true
	}
	return 0, false, false
}

// maxPendingPeers is far more than one device has in flight, so forged
// initiations would have to flood within one round trip to push its own out.
const maxPendingPeers = 256

// pendingPeers are new sources whose initiations await the server's answer,
// by sender index.
type pendingPeers struct {
	mu    sync.Mutex
	addrs map[uint32]*net.UDPAddr
	order []uint32 // oldest first
}

func (p *pendingPeers) add(index uint32, addr *net.UDPAddr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.addrs == nil {
		p.addrs = make(map[uint32]*net.UDPAddr)
	}
	if _, known := p.addrs[index]; !known {
		if len(p.order) == maxPendingPeers {
			delete(p.addrs, p.order[0])
			p.order = p.order[1:]
		}
		p.order = append(p.order, index)
	}
	p.addrs[index] = addr
}

// answered is the source that sent the initiation with index, or nil. An
// accepted handshake clears it; a cookie reply leaves it to try again.
func (p *pendingPeers) answered(index uint32, cookie bool) *net.UDPAddr {
	p.mu.Lock()
	defer p.mu.Unlock()
	addr := p.addrs[index]
	if addr != nil && !cookie {
		delete(p.addrs, index)
		p.order = slices.DeleteFunc(p.order, func(i uint32) bool { return i == index })
	}
	return addr
}
