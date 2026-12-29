package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	corehub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// hubResponse is the decrypted reply, as the TS rebuilt it into a Response.
type hubResponse struct {
	status int
	// text is JSON.stringify(inner.body), "" when the body was undefined.
	text string
}

func (r *hubResponse) ok() bool { return isOK(r.status) }

type hubFetchOptions struct {
	method  string
	headers []corehub.Header
	// body is the JSON text; "" for none.
	body string
	// cancel is the caller's own cancel; nil for none. The deadlines are set here.
	cancel context.Context
	// timeoutMs is allowed for finding a route, and again for the request
	// once one is found; 0 is the client's 15 s.
	timeoutMs float64
}

// deadlineSignal is a deadline of its own that the caller's cancel can also end.
func deadlineSignal(timeoutMs float64, cancel context.Context) (context.Context, context.CancelFunc) {
	parent := context.Background()
	if cancel != nil {
		parent = cancel
	}
	return context.WithTimeout(parent, nodeTimer(timeoutMs))
}

func cancelled(ctx context.Context) bool { return ctx != nil && ctx.Err() != nil }

// hubFetch is the unified fetch that encrypts all requests through the
// secure channel. Called with the loop held.
func (c *Client) hubFetch(path string, options hubFetchOptions) (*hubResponse, error) {
	timeoutMs := options.timeoutMs
	if timeoutMs == 0 {
		timeoutMs = c.timeoutMs
	}
	// Race, don't just await: the cascade is shared, so this call abandons it
	// on its own deadline too (a dead tunnel makes the cascade last minutes).
	deadline, stop := deadlineSignal(timeoutMs, options.cancel)
	defer stop()
	abortErr := func() error {
		if cancelled(options.cancel) {
			return &UnsentError{errors.New("Hub request aborted")}
		}
		return ErrPathTimeout
	}
	ensured := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		c.mu.Lock()
		close(started)
		err := c.ensureHub()
		c.mu.Unlock()
		ensured <- err
	}()
	// The TS evaluated ensureHub() before raceAbort looked at the signal, so
	// it ran up to its first await even for a call already cancelled. Do the
	// same: hand the lock over and take it back once ensureHub first yields.
	// Otherwise a cancelled call's ensureHub would run whenever the lock
	// next frees, possibly after the path was reset, starting a cascade the
	// TS never did.
	c.await(func() { <-started })
	var err error
	if deadline.Err() != nil {
		err = abortErr()
	} else {
		c.await(func() {
			select {
			case err = <-ensured:
			case <-deadline.Done():
				err = abortErr()
			}
		})
	}
	if err != nil {
		return nil, err
	}

	response, err := c.sendHubFetch(path, options)
	if err == nil {
		c.hubFailureStreak = 0
		c.hubResolutionFailedAtMs = 0
		return response, nil
	}
	// A user cancel says nothing about the path; the transports surface it
	// as a plain abort, converted to ConnectCancelledError only upstream.
	var cc *ConnectCancelledError
	if errors.As(err, &cc) || cancelled(options.cancel) {
		return nil, err
	}
	// Never sent, so the path is not to blame.
	if isSecureChannelUnavailable(err) {
		return nil, err
	}
	c.hubFailureStreak++
	if c.hubFailureStreak >= hubFailureLimit {
		c.logf("[hubFetch] Path failed repeatedly, forcing hub re-resolution")
		c.hubFailureStreak = 0
		c.hubReady = false
		c.dohResolvedIP = ""
		c.frontedHost = ""
		c.stopHubProxy()
	}
	return nil, err
}

// resolveRawResponse sends the sealed envelope over whichever transport is
// currently resolved, falling back from a TLS cert error on the normal path
// to DoH + direct IP. dialed is the address that fallback looked up, "" on
// any other path: the caller keeps it once the reply proves to be the hub's.
func (c *Client) resolveRawResponse(route, body string, signal context.Context, timeoutMs float64) (res *corehub.Response, dialed string, err error) {
	if active := c.activeProxy; active != nil {
		// CONNECT names the hub by hostname: the node resolves it (or pins
		// it, for REALITY), so a client with no cached IP still gets through.
		e := active.endpoint
		ms := timeoutMs
		c.await(func() {
			res, err = c.transport.FetchViaConnectProxy(handOver(signal), e.Port, hub.HubHostname, hub.HubHostname, route, corehub.ConnectProxyOptions{
				Method:        "POST",
				Headers:       sealedEnvelopeHeaders(),
				Body:          body,
				TimeoutMs:     &ms,
				ProxyUsername: e.ProxyUsername,
				ProxyPassword: e.ProxyPassword,
			})
		})
		return res, "", err
	}
	if host := c.frontedHost; host != "" {
		c.await(func() {
			res, err = c.fetchFronted(host, route, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: body, timeoutMs: timeoutMs, ctx: signal})
		})
		return res, "", err
	}
	if ip := c.dohResolvedIP; ip != "" {
		c.await(func() {
			res, err = c.fetchDohResolved(ip, route, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: body, timeoutMs: timeoutMs, ctx: signal})
		})
		return res, "", err
	}
	if !c.hubMethods.Normal {
		// Defensive: ensureHub() should already have failed when the
		// cleartext domain method is off and nothing else resolved a path.
		return nil, "", newError("Hub transport unavailable: the normal (cleartext domain) method is switched off")
	}

	url := "https://" + c.normalHost + route
	c.await(func() {
		if signal.Err() != nil {
			err = errAborted
			return
		}
		res, err = c.netFetchWithTimer(url, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: body, timeoutMs: timeoutMs, ctx: signal})
	})
	if err == nil {
		return res, "", nil
	}
	// TLS cert error (MITM proxy / corporate WiFi) — fall back to DoH + direct IP
	msg := err.Error()
	if !(strings.Contains(msg, "CERT") || strings.Contains(msg, "certificate") || strings.Contains(msg, "SSL")) {
		return nil, "", err
	}
	c.logf("[hubFetch] TLS cert error, falling back to DoH + direct IP")
	if !c.hubMethods.DirectIP {
		return nil, "", err
	}
	resolvedIP := c.resolveViaDoH(hub.HubHostname)
	if resolvedIP == "" {
		return nil, "", err
	}
	c.dohResolvedIP = resolvedIP
	c.setActiveHubMethod(hub.MethodDirectIP, strPtr(resolvedIP))
	c.await(func() {
		// Without the caller's cancel, as in the TS.
		res, err = c.fetchDohResolved(resolvedIP, route, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: body, timeoutMs: timeoutMs, ctx: context.WithoutCancel(signal)})
	})
	return res, resolvedIP, err
}

// reencodeBody is JSON.parse then the JSON.stringify sealing does: the body
// as it goes into the envelope. nil is undefined.
func reencodeBody(body string) ([]byte, error) {
	if body == "" {
		return nil, nil
	}
	parsed, err := parseJSON(body)
	if err != nil {
		return nil, err
	}
	text, ok := stringify(parsed)
	if !ok {
		return nil, nil
	}
	return []byte(text), nil
}

func (c *Client) sendHubFetch(path string, options hubFetchOptions) (*hubResponse, error) {
	method := options.method
	if method == "" {
		method = "GET"
	}
	headers := append(withoutHeader(options.headers, "X-Pangea-App"), corehub.Header{Name: "X-Pangea-App", Value: "desktop/" + c.appVersion})
	bodyObj, err := reencodeBody(options.body)
	if err != nil {
		return nil, err
	}

	sealed, err := c.sealRequest(method, path, headers, bodyObj)
	if err != nil {
		return nil, err
	}
	envelope, _ := json.Marshal(sealed.Envelope)
	envelopeJSON := string(envelope)

	// A deadline of its own, started here: the search for a route must not eat it.
	timeoutMs := options.timeoutMs
	if timeoutMs == 0 {
		timeoutMs = c.timeoutMs
	}
	signal, stop := deadlineSignal(timeoutMs, options.cancel)
	defer stop()
	var sending delivery
	signal = sending.follow(signal)
	rawResponse, dialed, err := c.resolveRawResponse(sealed.Route, envelopeJSON, signal, timeoutMs)
	c.noteHubTime(rawResponse)
	if err != nil {
		// The caller's own cancel is not the hub going quiet.
		if !cancelled(options.cancel) {
			detail := err.Error()
			if signal.Err() != nil {
				detail = "Hub API timeout (" + method + " " + path + ")"
			}
			err = &HubRequestUnansweredError{Message: detail}
		}
		if sending.neverSent() {
			err = &UnsentError{err}
		}
		return nil, err
	}
	responseText := rawResponse.Body

	if !isOK(rawResponse.Status) {
		return nil, newError("Secure channel error (%d): %s", rawResponse.Status, responseText)
	}

	// If response looks like HTML, the request is being intercepted (DPI /
	// captive portal). Fall back to DoH + direct IP to bypass interception.
	if startsWithMarkup(responseText) {
		if c.dohResolvedIP == "" && c.dohEnabled && c.hubMethods.DirectIP {
			c.logf("[hubFetch] Response intercepted (HTML), falling back to DoH")
			resolvedIP := c.resolveViaDoH(hub.HubHostname)
			if resolvedIP != "" {
				c.dohResolvedIP = resolvedIP
				c.setActiveHubMethod(hub.MethodDirectIP, strPtr(resolvedIP))
				// A relay or proxy answering with an error page is intercepted
				// too; drop both so the branch order in this method reaches the
				// DoH path just resolved.
				c.frontedHost = ""
				c.stopHubProxy()
				var retry *corehub.Response
				timeout := c.timeoutMs
				c.await(func() {
					retry, err = c.fetchDohResolved(resolvedIP, sealed.Route, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: envelopeJSON, timeoutMs: timeout})
				})
				if err != nil {
					return nil, err
				}
				if !isOK(retry.Status) {
					return nil, newError("Secure channel error via DoH (%d): %s", retry.Status, retry.Body)
				}
				if startsWithMarkup(retry.Body) {
					return nil, newError("Response intercepted even via DoH")
				}
				inner, err := openReply(sealed, retry.Body)
				if err != nil {
					return nil, err
				}
				c.rememberHubIP(resolvedIP)
				return innerToResponse(inner)
			}
		}
		return nil, newError("Response intercepted (HTML returned instead of JSON)")
	}

	// Decrypt the response
	inner, err := openReply(sealed, responseText)
	if err != nil {
		return nil, err
	}
	if dialed != "" {
		c.rememberHubIP(dialed)
	}
	return innerToResponse(inner)
}

// innerToResponse is `new Response(JSON.stringify(inner.body), { status: inner.status })`.
func innerToResponse(inner any) (*hubResponse, error) {
	body, err := read(inner, "body")
	if err != nil {
		return nil, err
	}
	statusValue := get(inner, "status")
	status := 200
	if !isNullish(statusValue) {
		f := math.NaN()
		switch s := statusValue.(type) {
		case float64:
			f = s
		case string:
			f = clientkit.JSNumber(s)
		case bool:
			if s {
				f = 1
			} else {
				f = 0
			}
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			f = 0
		}
		f = math.Trunc(f)
		if f < 200 || f > 599 {
			return nil, &RangeError{Message: `init["status"] must be in the range of 200 to 599, inclusive.`}
		}
		status = int(f)
	}
	text, _ := stringify(body)
	return &hubResponse{status: status, text: text}, nil
}

// RangeError is a value the Fetch API's Response refused.
type RangeError struct{ Message string }

func (e *RangeError) Error() string { return e.Message }

// hubRequest is the authenticated JSON request. ctx is the caller's cancel
// (Stop mid-connect); nil for none. body Undefined (or nil) is no body.
// parse reads the reply text; nil for parseJSON.
func (c *Client) hubRequest(method, route string, body any, ctx context.Context, parse func(string) (any, error)) (any, error) {
	result, err := c.hubRequestInner(method, route, body, ctx, parse)
	if err != nil && cancelled(ctx) {
		// "The user stopped this", not "the hub is slow": the caller turns a
		// cancellation into an idle UI, not an error toast.
		if NeverSent(err) {
			return nil, &UnsentError{&ConnectCancelledError{}}
		}
		return nil, &ConnectCancelledError{}
	}
	return result, err
}

func (c *Client) hubRequestInner(method, route string, body any, ctx context.Context, parse func(string) (any, error)) (any, error) {
	if parse == nil {
		parse = parseJSON
	}
	headers := []corehub.Header{{Name: "Content-Type", Value: "application/json"}}
	if c.licenseKey != nil && *c.licenseKey != "" {
		headers = append(headers, corehub.Header{Name: "X-License-Key", Value: *c.licenseKey})
	}
	text := ""
	if truthy(body) {
		text, _ = stringify(body)
	}
	response, err := c.hubFetch(route, hubFetchOptions{method: method, headers: headers, body: text, cancel: ctx})
	if err != nil {
		return nil, err
	}
	if !response.ok() {
		// Check this before the auth branch: an expired subscription is a
		// 403, but it must not log the user out (see SubscriptionExpiredError).
		if strings.Contains(response.text, "SUBSCRIPTION_EXPIRED") {
			return nil, &SubscriptionExpiredError{Message: "Your subscription has expired. Top up or resubscribe to reconnect."}
		}
		if response.status == 401 || response.status == 403 || strings.Contains(response.text, "DEVICE_NOT_REGISTERED") {
			return nil, &AuthError{Message: "Hub API auth error (" + jsNum(float64(response.status)) + "): " + response.text, Status: response.status}
		}
		return nil, newError("Hub API error (%d): %s", response.status, response.text)
	}
	if response.text == "" {
		return clientkit.Undefined, nil
	}
	return parse(response.text)
}

// AnonymousRequest is a sealed request with no license key on it: same
// channel and path as everything else, but the hub cannot tie it to an
// account. ctx is the caller's cancel; timeoutMs 0 is the default 15 s.
// body Undefined is none. The reply body is Undefined when empty.
func (c *Client) AnonymousRequest(ctx context.Context, method, route string, body any, timeoutMs float64) (status int, reply any, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	text := ""
	if body != clientkit.Undefined {
		text, _ = stringify(body)
	}
	response, err := c.hubFetch(route, hubFetchOptions{
		method:    method,
		headers:   []corehub.Header{{Name: "Content-Type", Value: "application/json"}},
		body:      text,
		cancel:    ctx,
		timeoutMs: timeoutMs,
	})
	if err != nil {
		return 0, nil, err
	}
	if response.text == "" {
		return response.status, clientkit.Undefined, nil
	}
	reply, err = parseJSON(response.text)
	if err != nil {
		return 0, nil, err
	}
	return response.status, reply, nil
}
