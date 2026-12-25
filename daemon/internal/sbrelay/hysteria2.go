package sbrelay

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// hysteria2HopInterval is how often the client rotates to another port in
// RemotePorts. Matches Hysteria's own default.
const hysteria2HopInterval = 30 * time.Second

const obfsTypeSalamander = "salamander"

// NewHysteria2 is Hysteria2 over QUIC, scrambled with Salamander.
func NewHysteria2(logs *state.LogStore) *Manager[state.Hysteria2Profile] {
	return &Manager[state.Hysteria2Profile]{name: "hysteria2", source: state.SourceDaemon, logs: logs, build: buildHysteria2}
}

func buildHysteria2(p state.Hysteria2Profile) (spec, error) {
	host := strings.TrimSpace(p.RemoteHost)
	if err := validatePorts("hysteria2", host, p.RemotePort, p.LocalPort, p.TargetPort); err != nil {
		return spec{}, err
	}
	if p.Password == "" {
		return spec{}, errors.New("hysteria2 password is required")
	}
	if p.ObfsPassword == "" {
		return spec{}, errors.New("hysteria2 obfsPassword is required")
	}
	if p.UpMbps < 0 || p.DownMbps < 0 {
		return spec{}, errors.New("hysteria2 upMbps and downMbps must be >= 0")
	}
	// Insecure without a pin lets an on-path attacker terminate TLS unnoticed.
	if p.Insecure && p.PinSHA256 == "" {
		return spec{}, errors.New("hysteria2 insecure requires pinSha256 to be set")
	}
	for _, r := range p.RemotePorts {
		if err := validatePortRange(r); err != nil {
			return spec{}, fmt.Errorf("hysteria2 remotePorts: %w", err)
		}
	}
	tls := &option.OutboundTLSOptions{Enabled: true, ServerName: p.ServerName, Insecure: p.Insecure}
	if p.PinSHA256 != "" {
		pin, err := decodePin(p.PinSHA256)
		if err != nil {
			return spec{}, fmt.Errorf("hysteria2 %w", err)
		}
		tls.CertificatePublicKeySHA256 = badoption.Listable[[]byte]{pin}
	}
	options := &option.Hysteria2OutboundOptions{
		DialerOptions:               protectedDialer(),
		ServerOptions:               option.ServerOptions{Server: host, ServerPort: uint16(p.RemotePort)},
		UpMbps:                      p.UpMbps,
		DownMbps:                    p.DownMbps,
		Obfs:                        &option.Hysteria2Obfs{Type: obfsTypeSalamander, Password: p.ObfsPassword},
		Password:                    p.Password,
		OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{TLS: tls},
	}
	if len(p.RemotePorts) > 0 {
		options.ServerPorts = badoption.Listable[string](p.RemotePorts)
		options.HopInterval = badoption.Duration(hysteria2HopInterval)
	}
	return spec{
		outbound:   option.Outbound{Type: C.TypeHysteria2, Tag: outboundTag, Options: options},
		remote:     net.JoinHostPort(host, strconv.Itoa(p.RemotePort)),
		targetHost: targetHost(""),
		targetPort: targetPort(p.TargetPort),
		localPort:  p.LocalPort,
	}, nil
}

// validatePortRange checks a single "start:end" entry, the format sing-quic's
// ParsePorts accepts. Both bounds must be valid ports with start <= end.
func validatePortRange(r string) error {
	start, end, ok := strings.Cut(r, ":")
	if !ok {
		return fmt.Errorf("bad port range %q (want start:end)", r)
	}
	lo, err := strconv.Atoi(start)
	if err != nil || lo < 1 || lo > 65535 {
		return fmt.Errorf("bad port range %q", r)
	}
	hi, err := strconv.Atoi(end)
	if err != nil || hi < lo || hi > 65535 {
		return fmt.Errorf("bad port range %q", r)
	}
	return nil
}
