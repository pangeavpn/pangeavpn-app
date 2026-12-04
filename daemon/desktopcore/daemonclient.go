package desktopcore

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"

// The daemon client lives in its own package so the main-process port
// (desktopcore/mainproc) can use it without importing desktopcore. These
// are its old names here.

// DefaultDaemonURL is where the privileged daemon serves its local API.
const DefaultDaemonURL = daemonclient.DefaultDaemonURL

var (
	ErrTransportExhausted = daemonclient.ErrTransportExhausted
	ErrHostOffline        = daemonclient.ErrHostOffline
	ErrNoDaemonToken      = daemonclient.ErrNoDaemonToken
	ErrDaemonUnauthorized = daemonclient.ErrDaemonUnauthorized
	NewDaemonClient       = daemonclient.NewDaemonClient
	SignedAuthorization   = daemonclient.SignedAuthorization
)

type (
	DaemonClient            = daemonclient.DaemonClient
	DaemonClientOptions     = daemonclient.DaemonClientOptions
	DaemonHTTPError         = daemonclient.DaemonHTTPError
	DaemonRequestError      = daemonclient.DaemonRequestError
	OkResponse              = daemonclient.OkResponse
	ConnectOptions          = daemonclient.ConnectOptions
	DisconnectOptions       = daemonclient.DisconnectOptions
	SplitTunnelConfig       = daemonclient.SplitTunnelConfig
	SplitTunnelWriteBody    = daemonclient.SplitTunnelWriteBody
	SplitTunnelInvalid      = daemonclient.SplitTunnelInvalid
	SplitTunnelResult       = daemonclient.SplitTunnelResult
	HubProxy                = daemonclient.HubProxy
	SsProxyProfile          = daemonclient.SsProxyProfile
	RealityProxyProfile     = daemonclient.RealityProxyProfile
	EngageKillSwitchOptions = daemonclient.EngageKillSwitchOptions
	connectBody             = daemonclient.ConnectBody
)

// DefaultSplitTunnelConfig is what GET /split-tunnel falls back to.
var DefaultSplitTunnelConfig = daemonclient.DefaultSplitTunnelConfig
