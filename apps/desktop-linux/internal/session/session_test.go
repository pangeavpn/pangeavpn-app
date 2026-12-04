package session

import "testing"

func TestStatusEventsDriveTheView(t *testing.T) {
	v := Initial().Apply([]byte(`{"type":"status","data":{"state":"CONNECTING","activeTransport":"","connectingTransport":"tectonic"}}`))
	if v.State != "CONNECTING" || v.Transport != "tectonic" || !v.Active() || v.ButtonLabel() != "Disconnect" {
		t.Fatalf("connecting view = %+v", v)
	}
	v = v.Apply([]byte(`{"type":"status","data":{"state":"CONNECTED","activeTransport":"cdn","connectingTransport":""}}`))
	if v.Headline() != "Connected" || v.Transport != "cdn" {
		t.Fatalf("connected view = %+v", v)
	}
	v = v.Apply([]byte(`{"type":"status","data":{"state":"DISCONNECTING"}}`))
	if v.CanToggle() {
		t.Fatal("button usable while disconnecting")
	}
}

func TestAnUnreachableDaemonDisablesTheButton(t *testing.T) {
	v := Initial().Apply([]byte(`{"type":"daemon","data":{"reachable":false,"code":"daemon_unavailable"}}`))
	if v.Reachable || v.CanToggle() || v.Headline() != "Service not running" {
		t.Fatalf("view = %+v", v)
	}
}

func TestJunkEventsChangeNothing(t *testing.T) {
	for _, raw := range []string{``, `nope`, `{"type":"status","data":{}}`, `{"type":"other","data":1}`} {
		if got := Initial().Apply([]byte(raw)); got != Initial() {
			t.Errorf("%q changed the view to %+v", raw, got)
		}
	}
}

func TestDecodeReply(t *testing.T) {
	if r := DecodeReply([]byte(`{"ok":true,"result":{"reachable":true}}`)); !r.OK || string(r.Result) != `{"reachable":true}` {
		t.Fatalf("ok reply = %+v", r)
	}
	if r := DecodeReply([]byte(`{"ok":false,"error":{"code":"not_ported","message":"x"}}`)); r.OK || r.Error.Code != "not_ported" {
		t.Fatalf("error reply = %+v", r)
	}
	if r := DecodeReply([]byte(`garbage`)); r.OK || r.Error.Code != "internal" {
		t.Fatalf("garbage reply = %+v", r)
	}
}
