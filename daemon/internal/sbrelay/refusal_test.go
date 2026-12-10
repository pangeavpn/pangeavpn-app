package sbrelay

import (
	"net/http"
	"strings"
	"testing"
)

func TestRedirectTargetKeepsHostAndPathOnly(t *testing.T) {
	for in, want := range map[string]string{
		"https://gateway.zscalerone.net/auD?origurl=https%3A%2F%2Fsecret.example%2F&_ordtok=abc": "gateway.zscalerone.net/auD",
		"/blocked.html?u=me": "/blocked.html",
		"":                   "",
		"https://" + strings.Repeat("a", 200) + ".example/": strings.Repeat("a", 120),
	} {
		if got := redirectTarget(in); got != want {
			t.Errorf("redirectTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDescribeRefusalNamesTheFilterAndWhereItSends(t *testing.T) {
	resp := &http.Response{
		Status:     "307 Temporary Redirect",
		StatusCode: http.StatusTemporaryRedirect,
		Header:     http.Header{"Location": {"https://gateway.zscalerone.net/auD?origurl=x"}},
		Body:       http.NoBody,
	}
	got := describeRefusal(resp).String()
	want := "refused by a server that sends no Server header: 307 Temporary Redirect, redirecting to gateway.zscalerone.net/auD"
	if got != want {
		t.Fatalf("describeRefusal = %q, want %q", got, want)
	}
}
