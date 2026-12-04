package desktopcore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// A port of apps/desktop/src/main/daemonClient.ts. Behaviour — timeouts,
// token fall-through, error kinds and messages, one socket per request — must
// stay identical: the old daemonClient.test.ts runs against this through
// apps/desktop/conformance.

// DefaultDaemonURL is where the privileged daemon serves its local API.
const DefaultDaemonURL = "http://127.0.0.1:8787"

const (
	defaultRequestTimeout = 5 * time.Second
	// Auto mode can spend 10s proving each configured transport end-to-end.
	connectTimeout    = 120 * time.Second
	disconnectTimeout = 45 * time.Second
	pingTimeout       = 1 * time.Second
	maxReplyBytes     = 16 << 20
)

// ErrTransportExhausted is TransportExhaustedError: no configured transport
// got traffic through.
var ErrTransportExhausted = errors.New("All configured transports failed")

// ErrHostOffline is HostOfflineError: the daemon found no route out and is
// holding the session until one returns.
var ErrHostOffline = errors.New("No internet connection")

// ErrNoDaemonToken: no token could be read at all.
var ErrNoDaemonToken = errors.New("daemon token not found")

// ErrDaemonUnauthorized: every token was refused.
var ErrDaemonUnauthorized = errors.New("daemon unauthorized (token mismatch)")

// DaemonHTTPError is DaemonHttpError: any non-2xx reply other than 401; the
// status tells an old daemon from a broken one.
type DaemonHTTPError struct {
	Status int
	Body   string
}

func (e *DaemonHTTPError) Error() string {
	return fmt.Sprintf("daemon request failed (%d): %s", e.Status, e.Body)
}

// DaemonRequestError is a request the client's own timer or its caller ended.
type DaemonRequestError struct {
	Cancelled bool // the caller's context ended it, not the timer
	Method    string
	Route     string
}

func (e *DaemonRequestError) Error() string {
	if e.Cancelled {
		return fmt.Sprintf("daemon request cancelled (%s %s)", e.Method, e.Route)
	}
	return fmt.Sprintf("daemon request timeout (%s %s)", e.Method, e.Route)
}

// DaemonClientOptions mirror the TS constructor's options.
type DaemonClientOptions struct {
	DefaultRequestTimeout time.Duration
	// SignRequests nil means "not on Windows": any interactive Windows user
	// can already read the token, so a bearer header leaks nothing there and
	// keeps working against an older daemon.
	SignRequests *bool
	// UserRoots returns the user's trusted roots as PEM, shared with the
	// daemon before each connect and switch.
	UserRoots func() string
}

// DaemonClient calls the daemon's local API.
type DaemonClient struct {
	baseURL        string
	tokens         func(context.Context) ([]string, error)
	defaultTimeout time.Duration
	sign           bool
	userRoots      func() string
	http           *http.Client
}

// NewDaemonClient builds a client. tokens returns the candidate tokens, most
// authoritative first.
func NewDaemonClient(baseURL string, tokens func(context.Context) ([]string, error), opts DaemonClientOptions) *DaemonClient {
	c := &DaemonClient{
		baseURL:        baseURL,
		tokens:         tokens,
		defaultTimeout: opts.DefaultRequestTimeout,
		sign:           goosName != "windows",
		userRoots:      opts.UserRoots,
		// One fresh socket per request (agent: false in the TS client): a
		// pooled keep-alive socket that dies quietly turns every later poll
		// into a timeout on a live daemon.
		http: &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}},
	}
	if c.defaultTimeout <= 0 {
		c.defaultTimeout = defaultRequestTimeout
	}
	if opts.SignRequests != nil {
		c.sign = *opts.SignRequests
	}
	if c.userRoots == nil {
		c.userRoots = userTrustedRootsPEM
	}
	return c
}

// OkResponse is the daemon's {"ok":true}.
type OkResponse struct {
	OK bool `json:"ok"`
}

// ConnectOptions are connect's and switch's optional fields. Each is sent
// only when set, so an older daemon never sees a field it does not know.
type ConnectOptions struct {
	AllowLAN             bool   `json:"allowLAN,omitempty"`
	Lockdown             bool   `json:"lockdown,omitempty"`
	PreferredTransport   string `json:"preferredTransport,omitempty"`
	DisableTransportRace bool   `json:"disableTransportRace,omitempty"`
	GamingMode           bool   `json:"gamingMode,omitempty"`
}

type connectBody struct {
	ProfileID string `json:"profileId"`
	ConnectOptions
}

// DisconnectOptions: reason names the teardown path for the daemon log, so a
// diagnostics report can attribute a disconnect after the app log has rolled.
type DisconnectOptions struct {
	KeepKillSwitch bool   `json:"keepKillSwitch,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// GetStatus returns the daemon's session state.
func (c *DaemonClient) GetStatus(ctx context.Context) (state.StatusResponse, error) {
	var out state.StatusResponse
	err := c.request(ctx, http.MethodGet, "/status", nil, 0, &out)
	return out, err
}

// Connect starts a session on a profile already stored with the daemon.
func (c *DaemonClient) Connect(ctx context.Context, profileID string, opts ConnectOptions) (OkResponse, error) {
	return c.connectLike(ctx, "/connect", profileID, opts)
}

// Switch moves a running session onto another profile.
func (c *DaemonClient) Switch(ctx context.Context, profileID string, opts ConnectOptions) (OkResponse, error) {
	return c.connectLike(ctx, "/switch", profileID, opts)
}

func (c *DaemonClient) connectLike(ctx context.Context, route, profileID string, opts ConnectOptions) (OkResponse, error) {
	c.shareUserRoots(ctx)
	var out OkResponse
	err := c.request(ctx, http.MethodPost, route, connectBody{ProfileID: profileID, ConnectOptions: opts}, connectTimeout, &out)
	return out, err
}

// Best effort: an older daemon answers 404, and its CDN dial keeps the system store alone.
func (c *DaemonClient) shareUserRoots(ctx context.Context) {
	err := c.request(ctx, http.MethodPost, "/user-roots", map[string]string{"pem": c.userRoots()}, 0, nil)
	var he *DaemonHTTPError
	if err != nil && !(errors.As(err, &he) && he.Status == http.StatusNotFound) {
		log.Printf("could not share the user's trusted roots with the daemon: %v", err)
	}
}

// Disconnect ends the session. With no options it sends no body at all.
func (c *DaemonClient) Disconnect(ctx context.Context, opts DisconnectOptions) (OkResponse, error) {
	var body any
	if opts.KeepKillSwitch || opts.Reason != "" {
		body = opts
	}
	var out OkResponse
	err := c.request(ctx, http.MethodPost, "/disconnect", body, disconnectTimeout, &out)
	return out, err
}

// Ping reports whether a daemon answers /ping (which needs no token) within 1s.
func (c *DaemonClient) Ping(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	status, _, err := c.httpRequest(ctx, http.MethodGet, "/ping", nil, nil)
	return err == nil && status == http.StatusOK
}

// Do sends one authenticated request, as daemonClient.ts request() does for
// every route. A zero timeout uses the client's default; out may be nil.
func (c *DaemonClient) Do(ctx context.Context, method, route string, body any, timeout time.Duration, out any) error {
	return c.request(ctx, method, route, body, timeout, out)
}

// request is daemonClient.ts request(): each token gets its own timer, which
// stays armed through the whole body read; 401 moves on to the next token.
func (c *DaemonClient) request(ctx context.Context, method, route string, body any, timeout time.Duration, out any) error {
	raw, err := c.tokens(ctx)
	if err != nil {
		return err
	}
	var tokens []string
	seen := map[string]bool{}
	for _, t := range raw {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		tokens = append(tokens, t)
	}
	if len(tokens) == 0 {
		return ErrNoDaemonToken
	}

	var payload []byte
	if body != nil {
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	if timeout <= 0 {
		timeout = c.defaultTimeout
	}

	for _, token := range tokens {
		auth := "Bearer " + token
		if c.sign {
			if auth, err = signedAuthorization(token, method, route, payload, time.Now()); err != nil {
				return err
			}
		}
		headers := map[string]string{"Content-Type": "application/json", "Authorization": auth}

		attempt, cancel := context.WithTimeout(ctx, timeout)
		status, text, err := c.httpRequest(attempt, method, route, headers, payload)
		timedOut := errors.Is(attempt.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return &DaemonRequestError{Cancelled: true, Method: method, Route: route}
			}
			if timedOut {
				return &DaemonRequestError{Method: method, Route: route}
			}
			return err
		}

		if status == http.StatusUnauthorized {
			continue
		}
		if status < 200 || status >= 300 {
			var reply struct {
				Error any `json:"error"`
			}
			if json.Unmarshal(text, &reply) == nil {
				switch reply.Error {
				case "transport_exhausted":
					return ErrTransportExhausted
				case "host_offline":
					return ErrHostOffline
				}
			}
			return &DaemonHTTPError{Status: status, Body: string(text)}
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(text, out)
	}
	return ErrDaemonUnauthorized
}

func (c *DaemonClient) httpRequest(ctx context.Context, method, route string, headers map[string]string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+route, reader)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, text, nil
}

// signedAuthorization must match requestSignature in
// daemon/internal/auth/middleware.go.
func signedAuthorization(token, method, route string, body []byte, now time.Time) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(raw[:])
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	bodyHash := sha256.Sum256(body)
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(method + "\n" + route + "\n" + ts + "\n" + nonce + "\n" + hex.EncodeToString(bodyHash[:])))
	return "Pangea-HMAC ts=" + ts + ",nonce=" + nonce + ",sig=" + hex.EncodeToString(mac.Sum(nil)), nil
}

// userTrustedRootsPEM is the default userRoots option, as userTrustedRootsPem
// is in the TS client: the roots this user's OS trusts that the daemon
// cannot see from its own account.
func userTrustedRootsPEM() string { return store.UserTrustedRootsPEM(nil) }
