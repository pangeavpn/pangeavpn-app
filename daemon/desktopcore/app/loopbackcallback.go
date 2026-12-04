package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/loopbackCallback.ts: a one-shot receiver for the browser
// sign-in redirect (http://127.0.0.1:<port>/callback?code=…&state=…). It
// accepts exactly one request whose state matches, then closes. Anything
// else is answered and ignored, so a stray or hostile request cannot end
// the wait.

// LoopbackPageText is the page shown to the browser.
type LoopbackPageText struct {
	// Done is shown after a good callback.
	Done string `json:"done"`
	// Invalid is shown when the request was not a valid callback for this sign-in.
	Invalid string `json:"invalid"`
}

// DefaultLoopbackText is the English page text.
var DefaultLoopbackText = LoopbackPageText{
	Done:    "Approved. Return to PangeaVPN to finish signing in. You can close this tab.",
	Invalid: "This sign-in link doesn't match the PangeaVPN app. Start again from the app.",
}

// LoopbackClosedError ends a wait that got no callback; Reason is
// "timeout" or "closed".
type LoopbackClosedError struct{ Reason string }

func (e *LoopbackClosedError) Error() string {
	if e.Reason == "timeout" {
		return "browser sign-in timed out"
	}
	return "browser sign-in was cancelled"
}

// LoopbackOptions configures one wait.
type LoopbackOptions struct {
	State     string
	TimeoutMs float64
	// Text defaults to DefaultLoopbackText.
	Text *LoopbackPageText
}

var securityHeaders = [][2]string{
	{"Content-Type", "text/html; charset=utf-8"},
	{"Cache-Control", "no-store"},
	{"Referrer-Policy", "no-referrer"},
	{"Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'"},
	{"X-Content-Type-Options", "nosniff"},
	{"X-Frame-Options", "DENY"},
}

var htmlSpecial = clientkit.MustCompileJS(`[&<>"']`, "g")

func escapeHTML(text string) string {
	return htmlSpecial.ReplaceFunc(text, func(m *clientkit.JSMatch) string {
		return "&#" + strconv.Itoa(int(m.Groups[0][0])) + ";"
	})
}

func loopbackPage(message string) string {
	return `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		"<title>PangeaVPN</title><style>body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;" +
		"font:16px/1.5 system-ui,sans-serif;background:#0f1115;color:#e8eaed;padding:16px;box-sizing:border-box}" +
		"p{max-width:28rem;text-align:center}@media (prefers-color-scheme:light){body{background:#fff;color:#1a1c20}}</style>" +
		"</head><body><p>" + escapeHTML(message) + "</p></body></html>"
}

// sameSecret compares the UTF-8 of both in constant time.
func sameSecret(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// nodeTimerDelay is setTimeout's delay: anything below 1, NaN, or past
// 2^31-1 ms becomes 1 ms.
func nodeTimerDelay(ms float64) time.Duration {
	if !(ms >= 1 && ms <= math.MaxInt32) {
		ms = 1
	}
	return time.Duration(math.Trunc(ms) * float64(time.Millisecond))
}

// LoopbackCallback is one listening wait.
type LoopbackCallback struct {
	// Port is the OS-assigned 127.0.0.1 port.
	Port int

	state  string
	text   LoopbackPageText
	server *http.Server

	mu       sync.Mutex
	finished bool
	timer    *time.Timer
	done     chan struct{}
	code     string
	err      error
}

// StartLoopbackCallback listens on 127.0.0.1 and waits for the callback.
func StartLoopbackCallback(opts LoopbackOptions) (*LoopbackCallback, error) {
	text := DefaultLoopbackText
	if opts.Text != nil {
		text = *opts.Text
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	l := &LoopbackCallback{
		Port:  ln.Addr().(*net.TCPAddr).Port,
		state: opts.State,
		text:  text,
		done:  make(chan struct{}),
	}
	// Node's defaults: a 60 s header timeout, 5 s keep-alive. OPTIONS * goes
	// to the handler, as every request did in Node.
	l.server = &http.Server{
		Handler:                      http.HandlerFunc(l.serve),
		ReadHeaderTimeout:            60 * time.Second,
		IdleTimeout:                  5 * time.Second,
		DisableGeneralOptionsHandler: true,
	}
	go func() { _ = l.server.Serve(ln) }()
	l.mu.Lock()
	l.timer = time.AfterFunc(nodeTimerDelay(opts.TimeoutMs), func() { l.fail("timeout") })
	l.mu.Unlock()
	return l, nil
}

// Code waits for the normalised code from the one accepted callback, or the
// *LoopbackClosedError that ended the wait.
func (l *LoopbackCallback) Code(ctx context.Context) (string, error) {
	select {
	case <-l.done:
		return l.code, l.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close stops listening; a pending Code fails with reason "closed".
func (l *LoopbackCallback) Close() { l.fail("closed") }

func (l *LoopbackCallback) fail(reason string) {
	l.mu.Lock()
	if l.finished {
		l.mu.Unlock()
		return
	}
	l.finished = true
	l.err = &LoopbackClosedError{Reason: reason}
	l.mu.Unlock()
	close(l.done)
	l.shutdown()
}

// shutdown is server.close() and closeAllConnections().
func (l *LoopbackCallback) shutdown() {
	l.mu.Lock()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	l.mu.Unlock()
	_ = l.server.Close()
}

func (l *LoopbackCallback) reply(w http.ResponseWriter, status int, message string, extra ...[2]string) {
	body := loopbackPage(message)
	h := w.Header()
	for _, kv := range append(append([][2]string{}, securityHeaders...), extra...) {
		h.Set(kv[0], kv[1])
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// nodeMethods is Node's http.METHODS: its parser refuses any other method.
var nodeMethods = map[string]bool{
	"ACL": true, "BIND": true, "CHECKOUT": true, "CONNECT": true, "COPY": true, "DELETE": true, "GET": true,
	"HEAD": true, "LINK": true, "LOCK": true, "M-SEARCH": true, "MERGE": true, "MKACTIVITY": true,
	"MKCALENDAR": true, "MKCOL": true, "MOVE": true, "NOTIFY": true, "OPTIONS": true, "PATCH": true,
	"POST": true, "PROPFIND": true, "PROPPATCH": true, "PURGE": true, "PUT": true, "QUERY": true,
	"REBIND": true, "REPORT": true, "SEARCH": true, "SOURCE": true, "SUBSCRIBE": true, "TRACE": true,
	"UNBIND": true, "UNLINK": true, "UNLOCK": true, "UNSUBSCRIBE": true,
}

// nodeRejects is what Node's HTTP parser refuses before any handler runs
// and net/http lets through: a method it does not know, or a target byte
// past ASCII.
func nodeRejects(r *http.Request) bool {
	if !nodeMethods[r.Method] {
		return true
	}
	for i := 0; i < len(r.RequestURI); i++ {
		if r.RequestURI[i] >= 0x80 {
			return true
		}
	}
	return false
}

// dropConnection is Node's answer to CONNECT with no "connect" listener:
// the socket is destroyed without a reply.
func dropConnection(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
		}
	}
}

// nodeParseError answers as Node's server does a request its parser
// refused: a bare 400, and the connection closed.
func nodeParseError(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, buf, err := hj.Hijack(); err == nil {
			_, _ = buf.WriteString("HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
			_ = buf.Flush()
			_ = conn.Close()
			return
		}
	}
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusBadRequest)
}

func (l *LoopbackCallback) serve(w http.ResponseWriter, r *http.Request) {
	if nodeRejects(r) {
		nodeParseError(w)
		return
	}
	if r.Method == http.MethodConnect {
		dropConnection(w)
		return
	}
	l.mu.Lock()
	finished := l.finished
	l.mu.Unlock()
	// Only the exact origin the website redirects to; a DNS-rebound name
	// pointing at 127.0.0.1 carries a different Host. An absolute-form
	// target (GET http://host/...) is refused too: net/http replaces the
	// Host header with the target's host, so the header the TS compared
	// cannot be checked. Browsers never send one.
	if finished || r.URL.Host != "" || r.Host != "127.0.0.1:"+strconv.Itoa(l.Port) {
		l.reply(w, http.StatusNotFound, l.text.Invalid)
		return
	}
	u, ok := parseRequestURL(r.RequestURI)
	if !ok {
		l.reply(w, http.StatusBadRequest, l.text.Invalid)
		return
	}
	if r.Method != http.MethodGet || u.pathname != "/callback" {
		l.reply(w, http.StatusNotFound, l.text.Invalid)
		return
	}
	state, hasState := searchParam(u.query, "state")
	code, hasCode := searchParam(u.query, "code")
	normalized, valid := "", false
	if hasCode {
		normalized, valid = NormalizeDesktopLinkCode(code)
	}
	if !hasState || state == "" || !sameSecret(state, l.state) || !valid {
		l.reply(w, http.StatusBadRequest, l.text.Invalid)
		return
	}

	l.mu.Lock()
	if l.finished {
		// Another callback won while this one was being checked.
		l.mu.Unlock()
		l.reply(w, http.StatusNotFound, l.text.Invalid)
		return
	}
	l.finished = true
	l.code = normalized
	l.mu.Unlock()
	l.reply(w, http.StatusOK, l.text.Done, [2]string{"Connection", "close"})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	l.shutdown()
	close(l.done)
}

// IsLoopbackClosed reports the reason a wait ended without a callback.
func IsLoopbackClosed(err error) (string, bool) {
	var closed *LoopbackClosedError
	if errors.As(err, &closed) {
		return closed.Reason, true
	}
	return "", false
}
