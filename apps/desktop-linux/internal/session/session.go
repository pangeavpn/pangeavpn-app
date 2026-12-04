// Package session turns desktopcore events into what the window shows. It
// has no GTK dependency, so it builds and tests anywhere.
package session

import "encoding/json"

// View is everything the main window renders.
type View struct {
	Reachable bool
	State     string // daemon state: DISCONNECTED, CONNECTING, CONNECTED, ...
	Transport string
}

// Initial is the view before the first event arrives.
func Initial() View { return View{Reachable: true, State: "DISCONNECTED"} }

// Active reports whether the button should offer Disconnect.
func (v View) Active() bool {
	switch v.State {
	case "CONNECTED", "CONNECTING", "ERROR":
		return true
	}
	return false
}

// CanToggle reports whether the connect button is usable.
func (v View) CanToggle() bool { return v.Reachable && v.State != "DISCONNECTING" }

// Headline is the main status line.
// TODO(i18n): from the shared translation table once a .po generator exists.
func (v View) Headline() string {
	if !v.Reachable {
		return "Service not running"
	}
	switch v.State {
	case "CONNECTED":
		return "Connected"
	case "CONNECTING":
		return "Connecting…"
	case "DISCONNECTING":
		return "Disconnecting…"
	case "ERROR":
		return "Connection problem"
	}
	return "Disconnected"
}

// ButtonLabel is the connect button's text.
func (v View) ButtonLabel() string {
	if v.Active() {
		return "Disconnect"
	}
	return "Connect"
}

// Apply folds one core event (desktopcore.Core.NextEvent JSON) into v.
// Unknown or malformed events leave v unchanged.
func (v View) Apply(raw []byte) View {
	var ev struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return v
	}
	switch ev.Type {
	case "daemon":
		var d struct {
			Reachable bool `json:"reachable"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			v.Reachable = d.Reachable
		}
	case "status":
		var s struct {
			State               string `json:"state"`
			ActiveTransport     string `json:"activeTransport"`
			ConnectingTransport string `json:"connectingTransport"`
		}
		if json.Unmarshal(ev.Data, &s) == nil && s.State != "" {
			v.State = s.State
			v.Transport = s.ActiveTransport
			if v.Transport == "" {
				v.Transport = s.ConnectingTransport
			}
		}
	}
	return v
}

// Reply is a decoded desktopcore.Core.Call envelope.
type Reply struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// DecodeReply parses a Call envelope; a malformed one reads as an internal error.
func DecodeReply(raw []byte) Reply {
	var r Reply
	if err := json.Unmarshal(raw, &r); err != nil || (!r.OK && r.Error == nil) {
		r.OK = false
		r.Error = &struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{Code: "internal", Message: "malformed core reply"}
	}
	return r
}
