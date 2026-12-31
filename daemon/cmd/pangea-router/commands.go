package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

func sortByLoad(list []server) {
	// Load is in percent. A server without one may well be down.
	load := func(sv server) float64 {
		if sv.Load == nil {
			return 100
		}
		return *sv.Load
	}
	slices.SortStableFunc(list, func(a, b server) int { return cmp.Compare(load(a), load(b)) })
}

func (s *service) serve(conn net.Conn) {
	defer conn.Close()
	var req request
	if json.NewDecoder(conn).Decode(&req) != nil {
		return
	}
	text, err := s.handle(req)
	a := answer{Text: text, Done: true}
	if err != nil {
		a.Error = err.Error()
	}
	_ = json.NewEncoder(conn).Encode(a)
}

func (s *service) handle(req request) (string, error) {
	switch req.Command {
	case "login":
		return s.signInAnswer(s.channel(bridge.ChAuthLogin, req.Arg))
	case "browser-start":
		return s.browserStart()
	case "browser-code":
		return s.signInAnswer(s.channel(bridge.ChAuthBrowserSignInCode, req.Arg))
	case "browser-retry":
		return s.signInAnswer(s.channel(bridge.ChAuthBrowserSignInRetry))
	case "devices":
		raw, err := s.channel(bridge.ChListDevices)
		if err != nil {
			return "", err
		}
		return deviceList(raw)
	case "remove-device":
		if req.Arg == "" {
			return "", errors.New("which device? run: pangea-router devices")
		}
		_, err := s.channel(bridge.ChRemoveDevice, req.Arg)
		return "Removed.", err
	case "logout":
		if _, err := s.disconnect(); err != nil {
			return "", err
		}
		_, err := s.channel(bridge.ChAuthLogout)
		return "Signed out.", err
	case "servers":
		list, err := s.servers()
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, sv := range list {
			fmt.Fprintf(&b, "%-24s %s\n", sv.ID, sv.Name)
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "connect":
		return s.connectCommand(req.Arg)
	case "disconnect":
		return s.disconnect()
	case "transport":
		return s.setTransport(req.Arg)
	case "dns":
		return s.setDNS(req.Arg)
	case "gaming":
		return s.setGaming(req.Arg)
	case "status":
		return s.statusText()
	}
	return "", fmt.Errorf("unknown command %q", req.Command)
}

func (s *service) signInAnswer(raw json.RawMessage, err error) (string, error) {
	if err != nil {
		return "", err
	}
	var st struct {
		Authenticated bool   `json:"authenticated"`
		Error         string `json:"error"`
		FriendlyName  string `json:"friendlyName"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return "", err
	}
	if st.Error == "DEVICE_LIMIT_REACHED" {
		return "", errors.New("the account has no place for another device; remove one (pangea-router devices), then: pangea-router login --retry")
	}
	if !st.Authenticated {
		return "", fmt.Errorf("sign-in failed: %s", st.Error)
	}
	return fmt.Sprintf("Signed in. This router is called %q in your device list.", st.FriendlyName), nil
}

func (s *service) browserStart() (string, error) {
	select {
	case <-s.signInURL:
	default:
	}
	raw, err := s.channel(bridge.ChAuthBrowserSignInStart)
	if err != nil {
		return "", err
	}
	var res struct {
		OK          bool   `json:"ok"`
		PairingCode string `json:"pairingCode"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	if !res.OK {
		return "", errors.New("could not start the browser sign-in")
	}
	select {
	case url := <-s.signInURL:
		return fmt.Sprintf("Open this address in a browser:\n\n  %s\n\nIt should show the pairing code %s.", url, res.PairingCode), nil
	case <-time.After(5 * time.Second):
		return "", errors.New("the core gave no address to open")
	}
}

func (s *service) connectCommand(id string) (string, error) {
	command := s.nextCommand()
	if !s.signedIn() {
		return "", errors.New("not signed in; run: pangea-router login")
	}
	w := wanted{On: true, Server: s.chosen()}
	if id == "auto" {
		w.Server = ""
	} else if id != "" {
		list, err := s.servers()
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(list, func(sv server) bool { return sv.ID == id }) {
			return "", fmt.Errorf("no server %q; run: pangea-router servers", id)
		}
		w.Server = id
	}
	if err := s.setWanted(command, w); err != nil {
		return "", err
	}
	s.syncNetwork(status{}, false)
	text, err := s.connect(id == "auto")
	if err != nil {
		return "", s.notConnected(err)
	}
	s.tick()
	return text, nil
}

// notConnected adds to err where that leaves the LAN.
func (s *service) notConnected(err error) error {
	chosen := s.chosen()
	switch {
	case errors.Is(err, errStopped):
		return err
	case errors.Is(err, errConnecting) && chosen != "":
		return fmt.Errorf("%w; the router goes to %s after that", err, chosen)
	case errors.Is(err, errConnecting):
		return err
	}
	if st, serr := s.status(); serr == nil && st.State == "CONNECTED" {
		switch chosen {
		case "":
			return fmt.Errorf("%w\nThe router stays on %s; to try again: pangea-router connect auto", err, st.ServerID)
		case st.ServerID:
			return fmt.Errorf("%w\nThe router is still on %s and keeps trying", err, st.ServerID)
		}
		return fmt.Errorf("%w\nThe router is still on %s and keeps trying; pangea-router connect %s ends that", err, st.ServerID, st.ServerID)
	}
	return fmt.Errorf("%w\nThe LAN stays offline while the router keeps trying; pangea-router disconnect ends that", err)
}

func (s *service) disconnect() (string, error) {
	if err := s.setWanted(s.nextCommand(), wanted{Server: s.chosen()}); err != nil {
		return "", err
	}
	_, _ = s.channel(bridge.ChCancelConnect)
	_, err := s.channel(bridge.ChDisconnect)
	// Even if the daemon failed: the user asked for the internet without the VPN.
	s.netMu.Lock()
	defer s.netMu.Unlock()
	if s.wantsOn() {
		return "Disconnected, but a newer connect has the VPN on again.", err
	}
	removeNetwork()
	clear(s.chains)
	s.lastTun = ""
	return "Disconnected. The LAN is not behind the VPN now.", err
}

func (s *service) wantsOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.want.On
}

func (s *service) chosen() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.want.Server
}

func (s *service) statusText() (string, error) {
	st, err := s.status()
	if err != nil {
		// Still an answer: the side switch reads "Stay on" from it.
		st = status{State: "NO DAEMON", Detail: "after a restart it waits for the clock to be set"}
	}
	s.mu.Lock()
	want, lastError := s.want, s.lastError
	s.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "State:       %s\n", st.State)
	for _, line := range [][2]string{{"Server", st.ServerID}, {"Transport", st.ActiveTransport}, {"Tunnel", tunnelInterface()}, {"Detail", st.Detail}, {"Last error", lastError}} {
		if line[1] != "" {
			fmt.Fprintf(&b, "%-12s %s\n", line[0]+":", line[1])
		}
	}
	fmt.Fprintf(&b, "Kill switch: %s\nStay on:     %s\nSigned in:   %s", yes(st.KillSwitchActive), yes(want.On), yes(s.signedIn()))
	return b.String(), nil
}

func yes(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// setTransport reads the setting back: the core takes a name it doesn't know for auto.
func (s *service) setTransport(name string) (string, error) {
	if name == "" {
		return "", errors.New("which transport? auto, tectonic, reality, cloak, ...")
	}
	if _, err := s.channel(bridge.ChSetPreferredTransport, name); err != nil {
		return "", err
	}
	raw, err := s.channel(bridge.ChGetPreferredTransport)
	if err != nil {
		return "", err
	}
	var got string
	if err := json.Unmarshal(raw, &got); err != nil {
		return "", err
	}
	if got != name {
		return "", fmt.Errorf("no transport %q; it is now %s", name, got)
	}
	return "Transport: " + got + ".", nil
}

func (s *service) setGaming(value string) (string, error) {
	if value != "on" && value != "off" {
		return "", errors.New("say on or off")
	}
	if _, err := s.channel(bridge.ChSetGamingMode, value == "on"); err != nil {
		return "", err
	}
	raw, err := s.channel(bridge.ChGetGamingMode)
	if err != nil {
		return "", err
	}
	if (string(raw) == "true") != (value == "on") {
		return "", errors.New("the core did not take the setting over")
	}
	return "Gaming mode: " + value + ".", nil
}

// deviceList shows what the hub knows of each device, whatever fields it sends.
func deviceList(raw json.RawMessage) (string, error) {
	var devices []map[string]any
	if err := json.Unmarshal(raw, &devices); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, d := range devices {
		var fields []string
		for key, value := range d {
			if value != nil && value != "" && !strings.Contains(strings.ToLower(key), "key") {
				fields = append(fields, fmt.Sprintf("%s=%v", key, value))
			}
		}
		slices.Sort(fields)
		b.WriteString(strings.Join(fields, "  ") + "\n")
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// dnsServers reads the argument of the dns command. None stands for the VPN's own.
func dnsServers(arg string) ([]string, error) {
	switch arg {
	case "":
		return nil, errors.New("which servers? addresses, adguard or default")
	case "default":
		return []string{}, nil
	case "adguard":
		return []string{"94.140.14.14", "94.140.15.15"}, nil
	}
	servers := strings.FieldsFunc(arg, func(r rune) bool { return r == ' ' || r == ',' })
	for _, server := range servers {
		if addr, err := netip.ParseAddr(server); err != nil || !addr.Is4() {
			return nil, fmt.Errorf("%q is not an IPv4 address", server)
		}
	}
	return servers, nil
}

func (s *service) setDNS(arg string) (string, error) {
	servers, err := dnsServers(arg)
	if err != nil {
		return "", err
	}
	if _, err := s.channel(bridge.ChSetCustomDns, servers); err != nil {
		return "", err
	}
	raw, err := s.channel(bridge.ChGetCustomDns)
	if err != nil {
		return "", err
	}
	var got []string
	if err := json.Unmarshal(raw, &got); err != nil {
		return "", err
	}
	if !slices.Equal(got, servers) {
		return "", fmt.Errorf("the core took over %v instead", got)
	}
	if len(got) == 0 {
		return "DNS: the VPN's own.", nil
	}
	return "DNS: " + strings.Join(got, ", ") + ".", nil
}
