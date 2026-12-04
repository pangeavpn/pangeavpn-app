package app

// Port of src/main/statusNotifications.ts: which OS notification a
// tray-status transition deserves, if any.

// StatusNotificationKind is the notification to show; "" means none.
type StatusNotificationKind string

const (
	NotifyNone         StatusNotificationKind = ""
	NotifyConnected    StatusNotificationKind = "connected"
	NotifyReconnecting StatusNotificationKind = "reconnecting"
	NotifyRestored     StatusNotificationKind = "restored"
	NotifyDisconnected StatusNotificationKind = "disconnected"
	NotifyBlocking     StatusNotificationKind = "blocking"
)

// StatusSnapshot is one tray status.
type StatusSnapshot struct {
	State        string
	Reconnecting bool
	// KillSwitchActive is the TS's `killSwitchActive === true`.
	KillSwitchActive bool
}

// troubled: ERROR covers both a dropped session mid-retry and an
// unreachable daemon; reconnecting covers the daemon rebuilding through
// CONNECTING.
func troubled(s StatusSnapshot) bool {
	return s.State == "ERROR" || s.Reconnecting
}

// blocking: the daemon is fail-closed with no tunnel up. To a user who
// can't see why, this is indistinguishable from broken internet, so it
// must be announced.
func blocking(s StatusSnapshot) bool {
	return troubled(s) && s.KillSwitchActive
}

// StatusNotificationKindFor decides the notification for prev -> next;
// prev is nil on the first snapshot.
func StatusNotificationKindFor(prev *StatusSnapshot, next StatusSnapshot) StatusNotificationKind {
	if next.State == "CONNECTED" && !next.Reconnecting {
		if prev == nil {
			return NotifyNone
		}
		if prev.State == "CONNECTED" && !prev.Reconnecting {
			return NotifyNone
		}
		if troubled(*prev) {
			return NotifyRestored
		}
		return NotifyConnected
	}
	// First sight of an already-blocking daemon (app start into crash
	// recovery): the only chance to say the kill switch, not the ISP, is
	// holding traffic.
	if prev == nil {
		if blocking(next) {
			return NotifyBlocking
		}
		return NotifyNone
	}
	if troubled(next) && prev.State == "CONNECTED" && !troubled(*prev) {
		return NotifyReconnecting
	}
	// Only a session the user actually had is worth announcing the end of;
	// a failed or cancelled connect never notifies.
	if next.State == "DISCONNECTED" && (prev.State == "CONNECTED" || prev.State == "DISCONNECTING") {
		return NotifyDisconnected
	}
	return NotifyNone
}
