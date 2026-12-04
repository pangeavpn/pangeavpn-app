package app

import "testing"

func TestStatusNotificationKind(t *testing.T) {
	at := func(state string, reconnecting bool) *StatusSnapshot {
		return &StatusSnapshot{State: state, Reconnecting: reconnecting}
	}
	cases := []struct {
		prev *StatusSnapshot
		next StatusSnapshot
		want StatusNotificationKind
	}{
		{at("CONNECTING", false), *at("CONNECTED", false), NotifyConnected},
		{at("CONNECTED", false), *at("CONNECTED", false), NotifyNone},
		{at("CONNECTED", false), *at("ERROR", false), NotifyReconnecting},
		{at("ERROR", false), *at("CONNECTING", true), NotifyNone},
		{at("CONNECTED", true), *at("CONNECTED", false), NotifyRestored},
		{at("DISCONNECTING", false), *at("DISCONNECTED", false), NotifyDisconnected},
		{at("CONNECTING", false), *at("DISCONNECTED", false), NotifyNone},
		{nil, StatusSnapshot{State: "ERROR", KillSwitchActive: true}, NotifyBlocking},
		{nil, StatusSnapshot{State: "CONNECTED", KillSwitchActive: true}, NotifyNone},
		{nil, *at("ERROR", false), NotifyNone},
	}
	for i, c := range cases {
		if got := StatusNotificationKindFor(c.prev, c.next); got != c.want {
			t.Errorf("case %d: got %q, want %q", i, got, c.want)
		}
	}
}
