package ui

import (
	"encoding/json"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// Payload shapes the renderer received over IPC (src/renderer/global.d.ts,
// @pangeavpn/shared-types). Optional members are pointers where index.ts
// tells absent from false or null.

type runningBlock struct {
	Running bool `json:"running"`
}

// interceptedBlock is the wss, cdn and cdnws blocks as interceptorOf reads
// them: interceptor names the issuer when a TLS-inspecting filter the user
// trusts carries the session. A daemon from before wss sends no wss block,
// and "" is `?.interceptor ?? ""`.
type interceptedBlock struct {
	Interceptor string `json:"interceptor"`
}

type wireguardBlock struct {
	Running     bool     `json:"running"`
	BytesIn     *float64 `json:"bytesIn"`
	BytesOut    *float64 `json:"bytesOut"`
	PostQuantum *bool    `json:"postQuantum"`
}

// StatusResponse is daemonApi.getStatus()'s reply. Raw keeps the whole
// object for the helpers that read it loosely (splitStatusOf).
type StatusResponse struct {
	State               string           `json:"state"`
	Detail              string           `json:"detail"`
	ActiveTransport     string           `json:"activeTransport"`
	ConnectingTransport string           `json:"connectingTransport"`
	Cloak               runningBlock     `json:"cloak"`
	WSS                 interceptedBlock `json:"wss"`
	CDN                 interceptedBlock `json:"cdn"`
	CDNWS               interceptedBlock `json:"cdnws"`
	Wireguard           wireguardBlock   `json:"wireguard"`
	KillSwitchActive    *bool            `json:"killSwitchActive"`
	Reconnecting        *bool            `json:"reconnecting"`
	Offline             *bool            `json:"offline"`
	TailscaleDNS        *bool            `json:"tailscaleDns"`
	ServerID            string           `json:"serverId"`
	Raw                 any              `json:"-"`
}

func (s *StatusResponse) UnmarshalJSON(data []byte) error {
	type plain StatusResponse
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*s = StatusResponse(v)
	return json.Unmarshal(data, &s.Raw)
}

func isTrue(b *bool) bool { return b != nil && *b }

// AuthUser and AuthState mirror global.d.ts.
type AuthUser struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type AuthState struct {
	Authenticated bool      `json:"authenticated"`
	User          *AuthUser `json:"user"`
	Error         string    `json:"error,omitempty"`
	FriendlyName  *string   `json:"friendlyName,omitempty"`
	SignInMethod  string    `json:"signInMethod,omitempty"`
	SessionEnded  bool      `json:"sessionEnded,omitempty"`
}

func (a AuthState) friendlyName() string {
	if a.FriendlyName == nil {
		return ""
	}
	return *a.FriendlyName
}

// ConnectResult mirrors global.d.ts.
type ConnectResult struct {
	OK            bool   `json:"ok"`
	Error         string `json:"error,omitempty"`
	ServerID      string `json:"serverId,omitempty"`
	EntryServerID string `json:"entryServerId,omitempty"`
}

// Server is a ServerInfo as the hub sent it. Raw is the object itself, sent
// back unchanged to cacheServers.
type Server struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Region      string          `json:"region"`
	Country     string          `json:"country"`
	Load        *float64        `json:"load"`
	Multihop    *bool           `json:"multihop"`
	Naive       bool            `json:"naive"`
	Reality     bool            `json:"reality"`
	Hysteria2   bool            `json:"hysteria2"`
	Shadowsocks bool            `json:"shadowsocks"`
	AnyTLS      bool            `json:"anytls"`
	TUIC        bool            `json:"tuic"`
	WSS         bool            `json:"wss"`
	CDN         bool            `json:"cdn"`
	CDNWS       bool            `json:"cdnws"`
	Snowflake   bool            `json:"snowflake"`
	Raw         json.RawMessage `json:"-"`
}

func (s *Server) UnmarshalJSON(data []byte) error {
	type plain Server
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*s = Server(v)
	s.Raw = append(json.RawMessage(nil), data...)
	return nil
}

func (s Server) MarshalJSON() ([]byte, error) {
	if s.Raw != nil {
		return s.Raw, nil
	}
	type plain Server
	return json.Marshal(plain(s))
}

func (s Server) view() view.ServerInfo {
	return view.ServerInfo{ID: s.ID, Name: s.Name, Region: s.Region, Country: s.Country, Load: s.Load, Multihop: isTrue(s.Multihop)}
}

func viewServers(list []*Server) []view.ServerInfo {
	out := make([]view.ServerInfo, len(list))
	for i, s := range list {
		out[i] = s.view()
	}
	return out
}

// SubscriptionInfo mirrors global.d.ts.
type SubscriptionInfo struct {
	Status    string  `json:"status"`
	Entitled  *bool   `json:"entitled"`
	Renews    bool    `json:"renews"`
	ExpiresAt *string `json:"expiresAt"`
}

// DeviceInfo mirrors global.d.ts.
type DeviceInfo struct {
	ID              string  `json:"id"`
	FriendlyName    *string `json:"friendlyName"`
	CreatedAt       string  `json:"createdAt"`
	Status          string  `json:"status"`
	IsCurrentDevice bool    `json:"isCurrentDevice"`
}

func (d DeviceInfo) name() string {
	if d.FriendlyName == nil {
		return ""
	}
	return *d.FriendlyName
}

// HubMethodFlags is a method → on map (directIp, reality, shadowsocks, fronted, normal).
type HubMethodFlags map[string]bool

// LastServer is getLastServer()'s reply.
type LastServer struct {
	LastServerID      *string `json:"lastServerId"`
	LastProfileID     *string `json:"lastProfileId"`
	LastEntryServerID *string `json:"lastEntryServerId"`
}

// MultihopPrefs mirrors global.d.ts.
type MultihopPrefs struct {
	Enabled       bool    `json:"enabled"`
	EntryServerID *string `json:"entryServerId"`
}

// LogEntry is one daemon log line.
type LogEntry struct {
	Ts     float64 `json:"ts"`
	Level  string  `json:"level"`
	Source string  `json:"source"`
	Msg    string  `json:"msg"`
}

// AccountNumberResult mirrors global.d.ts.
type AccountNumberResult struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// BrowserSignInStartResult mirrors global.d.ts.
type BrowserSignInStartResult struct {
	OK          bool   `json:"ok"`
	PairingCode string `json:"pairingCode"`
	Error       string `json:"error"`
}

// DiagnosticsSendResult mirrors global.d.ts.
type DiagnosticsSendResult struct {
	OK         bool   `json:"ok"`
	ReportCode string `json:"reportCode"`
	Reason     string `json:"reason"`
}

// UpdateInfo is checkForUpdates()'s reply and the updateAvailable push.
type UpdateInfo struct {
	Version   string `json:"version"`
	Available bool   `json:"available"`
	MacOnly   bool   `json:"macOnly"`
}

// DownloadResult is downloadUpdate()'s reply.
type DownloadResult struct {
	Mode          string `json:"mode"`
	InstallFailed bool   `json:"installFailed"`
}

// UpdateProgress is the updateProgress push.
type UpdateProgress struct {
	Phase   string   `json:"phase"`
	Percent *float64 `json:"percent"`
}

func strOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}
