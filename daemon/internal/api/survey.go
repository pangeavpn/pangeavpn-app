package api

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/survey"
)

// surveyTimeout bounds a whole survey; the app waits a little longer than this.
const surveyTimeout = 40 * time.Second

// Survey asks how this network treats each target's name (see package survey), trusting
// the roots the signed-in user trusts as the CDN and wss dials do.
func (s *Service) Survey(ctx context.Context, targets []survey.Target) []string {
	ctx, cancel := context.WithTimeout(ctx, surveyTimeout)
	defer cancel()
	s.userRootsMu.RLock()
	roots := s.userRootsPEM
	s.userRootsMu.RUnlock()
	return survey.Survey{Dial: surveyDial, UserRootsPEM: roots}.Run(ctx, targets)
}

// surveyDial pins each socket to the physical NIC as the CDN dial does, so a survey asks
// the network itself even while a tunnel is up. Under an engaged lock only the hosts it
// already permits get out, unless apps are excluded: the permit for those covers the
// daemon's pinned sockets too. A dial that is refused fails, and the survey line says so.
func surveyDial(ctx context.Context, host string, port int) (net.Conn, func(), error) {
	pin, err := acquireEdgePin(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	addr := net.JoinHostPort(pin.Server, strconv.Itoa(port))
	var conn net.Conn
	if pin.Dial != nil {
		conn, err = pin.Dial(ctx, "tcp", addr)
	} else {
		dialer := net.Dialer{Control: pin.Control()}
		conn, err = dialer.DialContext(ctx, "tcp4", addr)
	}
	if err != nil {
		pin.Release()
		return nil, nil, err
	}
	return conn, pin.Release, nil
}
