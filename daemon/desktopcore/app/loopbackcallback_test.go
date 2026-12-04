package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

const loopbackState = "sssssssssssssssssssssssssssssssssssssssssss"

// rawGet sends one request as written and returns the status line and body.
func rawGet(t *testing.T, port int, target, host, method string) (string, http.Header, string, error) {
	t.Helper()
	conn, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return "", nil, "", err
	}
	defer conn.Close()
	fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", method, target, host)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return "", nil, "", err
	}
	body, _ := io.ReadAll(res.Body)
	return res.Status, res.Header, string(body), nil
}

func TestLoopbackCallback(t *testing.T) {
	cb, err := StartLoopbackCallback(LoopbackOptions{State: loopbackState, TimeoutMs: 5000})
	if err != nil {
		t.Fatal(err)
	}
	defer cb.Close()
	host := fmt.Sprintf("127.0.0.1:%d", cb.Port)
	ok := "/callback?code=7k3mq-9xa2p&state=" + loopbackState
	for _, c := range []struct{ target, host, method, status string }{
		{"/", host, "GET", "404 Not Found"},
		{ok, "evil.example:1", "GET", "404 Not Found"},
		{ok, host, "POST", "404 Not Found"},
		{"/callback?code=7K3MQ9XA2P", host, "GET", "400 Bad Request"},
		{"/callback?code=short&state=" + loopbackState, host, "GET", "400 Bad Request"},
		{"//", host, "GET", "400 Bad Request"},
		{"http://" + host + ok, host, "GET", "404 Not Found"},
	} {
		status, h, _, err := rawGet(t, cb.Port, c.target, c.host, c.method)
		if err != nil || status != c.status {
			t.Errorf("%s %s (Host %s): %q %v", c.method, c.target, c.host, status, err)
		}
		if err == nil && h.Get("Content-Security-Policy") != "default-src 'none'; style-src 'unsafe-inline'" {
			t.Errorf("%s: missing hardened headers", c.target)
		}
	}
	status, h, body, err := rawGet(t, cb.Port, "/x/../callback?code=7k3mq-9xa2p&state="+loopbackState, host, "GET")
	if err != nil || status != "200 OK" || h.Get("Cache-Control") != "no-store" || !strings.Contains(body, "finish signing in") {
		t.Fatalf("callback: %q %v", status, err)
	}
	code, err := cb.Code(context.Background())
	if err != nil || code != "7K3MQ9XA2P" {
		t.Fatalf("code %q %v", code, err)
	}
	if _, _, _, err := rawGet(t, cb.Port, ok, host, "GET"); err == nil {
		t.Fatal("the server should be closed after the callback")
	}
}

func TestLoopbackCallbackEnds(t *testing.T) {
	cb, err := StartLoopbackCallback(LoopbackOptions{State: loopbackState, TimeoutMs: 50})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := cb.Code(ctx); err == nil || err.Error() != "browser sign-in timed out" {
		t.Fatalf("timeout: %v", err)
	}
	cb, err = StartLoopbackCallback(LoopbackOptions{State: loopbackState, TimeoutMs: 5000})
	if err != nil {
		t.Fatal(err)
	}
	cb.Close()
	if reason, ok := IsLoopbackClosed(func() error { _, err := cb.Code(ctx); return err }()); !ok || reason != "closed" {
		t.Fatalf("close: %q %v", reason, ok)
	}
}

func TestLoopbackPageEscapes(t *testing.T) {
	if got := escapeHTML(`<b a='1'>"&"</b>`); got != "&#60;b a=&#39;1&#39;&#62;&#34;&#38;&#34;&#60;/b&#62;" {
		t.Fatalf("got %q", got)
	}
}

func TestParseRequestURL(t *testing.T) {
	for target, want := range map[string]string{
		"/callback?x":            "/callback",
		"/x/%2E%2e/callback":     "/callback",
		`/x\..\callback`:         "/callback",
		"//evil.com/callback":    "/callback",
		"///callback":            "/",
		"*":                      "/*",
		"file:///C:/../callback": "/C:/callback",
		"foo://h/x/../callback":  "/callback",
		"/\xc3\xa9":              "/%C3%83%C2%A9", // bytes reach JS as latin1
	} {
		u, ok := parseRequestURL(target)
		if !ok || u.pathname != want {
			t.Errorf("%q: %q %v, want %q", target, u.pathname, ok, want)
		}
	}
	for _, target := range []string{"//", "//u@/x", "//h:99999/", "//1.2.3.256/", "//[::1/"} {
		if _, ok := parseRequestURL(target); ok {
			t.Errorf("%q should fail", target)
		}
	}
	if v, ok := searchParam("st%61te=a+b%20c&state=2", "state"); !ok || v != "a b c" {
		t.Errorf("searchParam: %q %v", v, ok)
	}
}
