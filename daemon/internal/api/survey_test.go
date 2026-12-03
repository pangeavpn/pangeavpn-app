package api

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/nicpin"
)

func TestSurvey_RefusesWhatItCannotAskAbout(t *testing.T) {
	const token = "survey-token"
	handler := NewHandler(token, newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}))
	target := `{"label":"wss","dial":"192.0.2.1","port":8443,"serverName":"node.example"}`
	many := strings.TrimSuffix(strings.Repeat(target+",", 17), ",")
	for name, tc := range map[string]struct {
		method, body string
		authed       bool
		want         int
	}{
		"unauthenticated":  {http.MethodPost, `{"targets":[` + target + `]}`, false, http.StatusUnauthorized},
		"GET":              {http.MethodGet, "", true, http.StatusMethodNotAllowed},
		"no targets":       {http.MethodPost, `{"targets":[]}`, true, http.StatusBadRequest},
		"too many targets": {http.MethodPost, `{"targets":[` + many + `]}`, true, http.StatusBadRequest},
		"address as name":  {http.MethodPost, `{"targets":[{"label":"wss","dial":"192.0.2.1","port":8443,"serverName":"192.0.2.1"}]}`, true, http.StatusBadRequest},
		"unknown field":    {http.MethodPost, `{"targets":[` + target + `],"extra":1}`, true, http.StatusBadRequest},
		"header in a path": {http.MethodPost, `{"targets":[{"label":"wss","dial":"192.0.2.1","port":8443,"serverName":"node.example","path":"/p\r\nX: y"}]}`, true, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(tc.method, "http://127.0.0.1/diagnostics/survey", strings.NewReader(tc.body))
		if tc.authed {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.want, rec.Body.String())
		}
	}
}

// The survey dials through the edge pin, as the CDN transport does, and trusts the roots
// the user handed over.
func TestSurvey_DialsThroughThePinAndTrustsTheUsersRoots(t *testing.T) {
	const token = "survey-token"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "<title>Inspected</title>")
	}))
	defer server.Close()
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())

	var pinned, released atomic.Int32
	orig := acquireEdgePin
	t.Cleanup(func() { acquireEdgePin = orig })
	acquireEdgePin = func(_ context.Context, host string) (*nicpin.Pin, error) {
		pinned.Add(1)
		return &nicpin.Pin{Server: "127.0.0.1", Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			conn, err := d.DialContext(ctx, network, address)
			return &countClose{Conn: conn, closed: &released}, err
		}}, nil
	}

	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{})
	svc.SetUserRoots(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})))
	body := fmt.Sprintf(`{"targets":[{"label":"cdn","dial":"edge.example","port":%s,"serverName":"example.com","path":"/p"}]}`, port)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/diagnostics/survey", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	NewHandler(token, svc).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp surveyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Lines) != 1 {
		t.Fatalf("response = %s (%v)", rec.Body.String(), err)
	}
	for _, want := range []string{"cdn example.com at edge.example:", "trusted only through a root of the user's own", `GET / 200 OK, page titled "Inspected"`} {
		if !strings.Contains(resp.Lines[0], want) {
			t.Errorf("line lacks %q: %s", want, resp.Lines[0])
		}
	}
	if pinned.Load() != 3 || released.Load() != 3 {
		t.Errorf("pinned %d and closed %d sockets, want 3 of each", pinned.Load(), released.Load())
	}
}

type countClose struct {
	net.Conn
	closed *atomic.Int32
}

func (c *countClose) Close() error {
	c.closed.Add(1)
	return c.Conn.Close()
}
