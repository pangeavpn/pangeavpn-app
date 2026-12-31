package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

const (
	tickInterval = 3 * time.Second
	maxBackoff   = 60 * time.Second
	// rebuildPatience is how long the daemon may go on rebuilding a session by itself. It only has the key it
	// was given; a new one comes from connecting again.
	rebuildPatience = 90 * time.Second
	// commandHeadStart is what a command gets to put the network in order before it connects.
	commandHeadStart = 15 * time.Second
)

// version is set with -ldflags "-X main.version=...".
var version = "0.0.0-router"

// core is what the service needs of the desktop core.
type core interface {
	Call(name string, args []byte) []byte
	NextEvent(timeout time.Duration) []byte
	Close()
}

type service struct {
	core core
	dir  string

	mu         sync.Mutex
	want       wanted
	commands   int // how many connects and disconnects were asked for
	wantedBy   int // which of them want is from
	signInURL  chan string
	connecting bool
	retryAt    time.Time
	backoff    time.Duration
	lastError  string
	avoid      string // the server the last failed attempt began with
	// suspectAt is when a connect beside a live session failed. The hub may have dropped the device from the
	// server it is still on; a later handshake shows that it hasn't.
	suspectAt   time.Time
	brokenSince time.Time // since when the daemon has had a session to rebuild

	clock      clock  // nil counts as one that is right
	await      func() // gives a time service the chance to set it; may be nil
	clockKnown bool   // it has been compared with the hub's
	askingTime bool
	askAgain   time.Time // not before this
	askWait    time.Duration

	netMu   sync.Mutex // the network is changed by one goroutine at a time
	chains  map[string]string
	lastTun string
}

func runService(dir string) error {
	if err := os.MkdirAll(dir, 0o711); err != nil {
		return err
	}
	// The core keeps its settings and sign-in below these.
	for key, value := range map[string]string{"HOME": dir, "XDG_CONFIG_HOME": filepath.Join(dir, "user")} {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	s := &service{
		core:      desktopcore.New(desktopcore.Options{Version: version}),
		dir:       dir,
		want:      loadWanted(dir),
		signInURL: make(chan string, 1),
		chains:    map[string]string{},
		clock:     systemClock{},
	}
	s.await = func() { awaitClock(s.clock, s.wantsOn, online, time.Sleep) }
	defer s.core.Close()
	go s.shell()
	if s.want.On {
		if err := applyGuard(); err != nil {
			log.Printf("guard: %v", err)
		}
	}
	// Not packaged: procd starts the daemon, the core must not.
	if _, err := s.call("app.ready", map[string]any{"argv": []string{"pangea-router", "--hidden"}, "isPackaged": false}); err != nil {
		return fmt.Errorf("start the core: %w", err)
	}

	_ = os.Remove(socketPath)
	old := syscallUmask(0o077)
	listener, err := net.Listen("unix", socketPath)
	syscallUmask(old)
	if err != nil {
		return err
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	tick := time.NewTicker(tickInterval)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			// The rules stay: stopping the service is not Disconnect.
			return nil
		case <-tick.C:
			s.tick()
		}
	}
}

// shell answers what the core asks of a desktop. There is no window, tray or display; an address to
// open is shown to whoever is signing in.
func (s *service) shell() {
	for {
		raw := s.core.NextEvent(time.Minute)
		if raw == nil {
			continue
		}
		s.logSignIn(raw)
		var ev struct {
			Type string `json:"type"`
			Data struct {
				ID     uint64            `json:"id"`
				Method string            `json:"method"`
				Args   []json.RawMessage `json:"args"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.Type != "host.call" {
			continue
		}
		if ev.Data.Method == "openExternal" && len(ev.Data.Args) > 0 {
			var url string
			if json.Unmarshal(ev.Data.Args[0], &url) == nil {
				select {
				case <-s.signInURL:
				default:
				}
				s.signInURL <- url
			}
		}
		if ev.Data.ID == 0 {
			continue
		}
		reply := map[string]any{"id": ev.Data.ID}
		if ev.Data.Method == "locale" {
			reply["result"] = "en-US"
		}
		if _, err := s.call("host.reply", reply); err != nil {
			log.Printf("answer %s: %v", ev.Data.Method, err)
		}
	}
}

// logSignIn: a browser sign-in that ends by its redirect has nobody waiting for the answer.
func (s *service) logSignIn(raw []byte) {
	var ev struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &ev) != nil || ev.Type != bridge.ChAuthBrowserSignInResult {
		return
	}
	text, err := s.signInAnswer(ev.Data, nil)
	if err != nil {
		text = err.Error()
	}
	log.Printf("browser sign-in: %s", text)
}

// call runs a method of the core with an object, or an IPC channel with a list of arguments.
func (s *service) call(name string, args any) (json.RawMessage, error) {
	in, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	var out struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(s.core.Call(name, in), &out); err != nil {
		return nil, err
	}
	if !out.OK {
		if out.Error == nil {
			return nil, errors.New("the core gave no reason")
		}
		return nil, fmt.Errorf("%s (%s)", out.Error.Message, out.Error.Code)
	}
	return out.Result, nil
}

func (s *service) channel(name string, args ...any) (json.RawMessage, error) {
	if args == nil {
		args = []any{}
	}
	return s.call(name, args)
}

type status struct {
	State            string `json:"state"`
	Detail           string `json:"detail"`
	ProfileID        string `json:"profileId"`
	ServerID         string `json:"serverId"`
	ActiveTransport  string `json:"activeTransport"`
	KillSwitchActive bool   `json:"killSwitchActive"`
	Reconnecting     bool   `json:"reconnecting"`
	Offline          bool   `json:"offline"`
	Exhausted        bool   `json:"transportsExhausted"`
	WireGuard        struct {
		LastHandshakeUnix int64 `json:"lastHandshakeUnix"`
	} `json:"wireguard"`
}

func (s *service) status() (status, error) {
	var st status
	raw, err := s.channel(bridge.ChGetStatus)
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	return st, err
}

func (s *service) signedIn() bool {
	raw, err := s.channel(bridge.ChAuthGetState)
	var st struct {
		Authenticated bool `json:"authenticated"`
	}
	return err == nil && json.Unmarshal(raw, &st) == nil && st.Authenticated
}

// tick keeps the network as it should be and connects when nobody else is about to.
func (s *service) tick() {
	st, err := s.status()
	s.syncNetwork(st, err == nil)
	if err == nil && s.strayLock(st) {
		if _, err := s.channel(bridge.ChDisconnect); err != nil {
			log.Printf("take the kill switch away: %v", err)
		}
		return
	}
	if err == nil && s.clockInDoubt(st, time.Now()) {
		go s.askTime()
	}
	if err == nil && s.due(st, time.Now()) && s.signedIn() {
		go func() {
			if _, err := s.connect(false); err != nil {
				log.Printf("connect: %v", err)
			}
		}()
	}
}

// strayLock: the daemon puts the lock of its last run back when it starts, also when a disconnect came while it was
// not there to hear it.
func (s *service) strayLock(st status) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.want.On && !s.connecting && st.KillSwitchActive
}

// due says whether it is time to connect, for a daemon in state st.
func (s *service) due(st status, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.State != "ERROR" && st.State != "CONNECTING" || st.Offline {
		s.brokenSince = time.Time{}
	} else if s.brokenSince.IsZero() {
		s.brokenSince = now
	}
	if st.WireGuard.LastHandshakeUnix > s.suspectAt.Unix() {
		s.suspectAt = time.Time{}
	}
	stuck := !s.brokenSince.IsZero() && now.Sub(s.brokenSince) >= rebuildPatience ||
		!s.suspectAt.IsZero()
	return s.want.On && !s.connecting && !now.Before(s.retryAt) && needsConnect(st, s.want.Server, stuck)
}

// needsConnect: the daemon rebuilds a session of its own, and waits by itself for a lost uplink. But it
// can't choose another server, and the core only does so beside a tray. stuck: the session's key may be one
// the hub has dropped, which the daemon can't mend either.
func needsConnect(st status, chosen string, stuck bool) bool {
	elsewhere := chosen != "" && st.ServerID != "" && st.ServerID != chosen
	switch st.State {
	case "DISCONNECTED":
		return true
	case "CONNECTED":
		return !st.Offline && (elsewhere || stuck)
	case "ERROR":
		return !st.Offline && (elsewhere || stuck || !st.Reconnecting || st.Exhausted)
	}
	return false
}

// provisionChannel is the way to first, the server a plan begins with. The hub gives the device to that server
// before the daemon hears of it, and the daemon refuses to connect beside a live session: that would leave the
// router on a server that no longer knows it. A session is switched instead, which also keeps the lock up. A
// broken one on the same server is connected again.
func provisionChannel(st status, first string) string {
	switch st.State {
	case "CONNECTED":
		return bridge.ChProvisionAndSwitch
	case "CONNECTING", "ERROR":
		if st.ServerID != "" && st.ServerID != first {
			return bridge.ChProvisionAndSwitch
		}
	}
	return bridge.ChProvisionAndConnect
}

func (s *service) syncNetwork(st status, known bool) {
	s.netMu.Lock()
	defer s.netMu.Unlock()
	if !s.wantsOn() {
		return // disconnect took everything away
	}
	if err := applyGuard(); err != nil {
		log.Printf("guard: %v", err)
	}
	tun := tunnelInterface()
	if err := applyFirewall(tun, s.chains); err != nil {
		log.Printf("firewall: %v", err)
	}
	if known && st.State == "CONNECTED" {
		if config, err := s.channel(bridge.ChGetConfig); err == nil {
			if servers := resolversOf(config, st.ProfileID); len(servers) > 0 {
				if err := applyDNS(servers); err != nil {
					log.Printf("dns: %v", err)
				}
			}
		}
		if tun != "" && tun != s.lastTun {
			if err := forgetConnections(); err != nil {
				log.Printf("old connections: %v", err)
			}
			s.lastTun = tun
		}
	}
	if tun == "" {
		s.lastTun = ""
	}
}

type server struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Load *float64 `json:"load"` // nil for a server the hub can't reach itself
}

func (s *service) servers() ([]server, error) {
	raw, err := s.channel(bridge.ChGetServers)
	if err != nil {
		return nil, err
	}
	var list []server
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("the hub lists no servers for this account")
	}
	return list, nil
}

// serverPlan is the order to try servers in: the chosen one alone, as another may be in another
// country, or without a choice all of them from the least busy. stay goes first then, and avoid last.
func serverPlan(list []server, chosen, stay, avoid string) []string {
	if chosen != "" {
		return []string{chosen}
	}
	rest := slices.Clone(list)
	sortByLoad(rest)
	var plan []string
	for _, r := range rest {
		plan = append(plan, r.ID)
	}
	if i := slices.Index(plan, stay); i > 0 {
		plan = slices.Insert(slices.Delete(plan, i, i+1), 0, stay)
	}
	if i := slices.Index(plan, avoid); i >= 0 {
		plan = append(slices.Delete(plan, i, i+1), avoid)
	}
	return plan
}

var (
	errConnecting = errors.New("already connecting")
	errStopped    = errors.New("disconnected meanwhile")
	errOvertaken  = errors.New("a newer connect or disconnect came in meanwhile")
)

// connect goes to the chosen server. Without one a live session stays where it is, unless leave asks for the
// least busy server.
func (s *service) connect(leave bool) (text string, err error) {
	s.mu.Lock()
	if s.connecting {
		s.mu.Unlock()
		return "", errConnecting
	}
	s.connecting = true
	s.mu.Unlock()
	var first string
	var beside bool // a live session
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.connecting = false
		s.brokenSince = time.Time{}
		if err == nil {
			s.backoff, s.lastError, s.retryAt, s.suspectAt, s.avoid = 0, "", time.Time{}, time.Time{}, ""
			return
		}
		if first != "" {
			s.avoid = first
		}
		if beside {
			s.suspectAt = time.Now()
		}
		s.backoff = min(max(2*s.backoff, 5*time.Second), maxBackoff)
		s.retryAt = time.Now().Add(s.backoff)
		s.lastError = err.Error()
	}()

	// Switched on right after a start: the lock would shut the time servers out.
	if st, err := s.status(); err == nil && s.await != nil && !st.KillSwitchActive {
		s.await()
		if !s.wantsOn() {
			return "", errStopped
		}
	}
	// Without it the lock would cut the router off from its own LAN, DHCP and this session included.
	if _, err := s.channel(bridge.ChSetAllowLan, true); err != nil {
		return "", fmt.Errorf("allow the LAN: %w", err)
	}
	if raw, err := s.channel(bridge.ChGetAllowLan); err != nil || strings.TrimSpace(string(raw)) != "true" {
		return "", fmt.Errorf("allow the LAN: not taken over (%s, %v)", raw, err)
	}
	list, err := s.servers()
	// The hub answers whatever the time is here, but gives nothing to a clock that is more than a day off.
	if s.setClock() && err != nil {
		list, err = s.servers()
	}
	if err != nil {
		return "", err
	}
	st, err := s.status()
	if err != nil {
		return "", fmt.Errorf("the daemon does not answer: %w", err)
	}
	stay := ""
	if st.State == "CONNECTED" && !leave {
		stay = st.ServerID
	}
	// Read now, as the list can take long: disconnect or another choice may have come in.
	s.mu.Lock()
	want, avoid := s.want, s.avoid
	s.mu.Unlock()
	if !want.On {
		return "", errStopped
	}
	plan := serverPlan(list, want.Server, stay, avoid)
	first, beside = plan[0], st.State == "CONNECTED"
	raw, err := s.channel(provisionChannel(st, first), plan)
	if err != nil {
		return "", err
	}
	if !s.wantsOn() {
		// Disconnect came before the core had an attempt to cancel. Its network rules are gone, so a session
		// that came up all the same would only cut the LAN off.
		if _, err := s.channel(bridge.ChDisconnect); err != nil {
			return "", err
		}
		return "", errStopped
	}
	var res struct {
		OK       bool   `json:"ok"`
		Error    string `json:"error"`
		ServerID string `json:"serverId"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	if !res.OK {
		if res.Error == "" {
			res.Error = "refused"
		}
		return "", fmt.Errorf("not connected: %s", res.Error)
	}
	name := res.ServerID
	for _, sv := range list {
		if sv.ID == res.ServerID && sv.Name != "" {
			name = sv.Name
		}
	}
	return "Connected to " + name + ".", nil
}

// nextCommand gives a connect or disconnect its number. A command takes it first of all, as it may be slow.
func (s *service) nextCommand() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands++
	return s.commands
}

// setWanted is for the command with that number, unless a newer one has already said what is wanted.
func (s *service) setWanted(command int, w wanted) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if command < s.wantedBy {
		return errOvertaken
	}
	if err := saveWanted(s.dir, w); err != nil {
		return err
	}
	s.want, s.wantedBy = w, command
	// The command connects by itself; the ticker only steps in if it doesn't.
	s.retryAt, s.backoff = time.Now().Add(commandHeadStart), 0
	return nil
}
