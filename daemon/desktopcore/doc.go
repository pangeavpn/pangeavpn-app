// Package desktopcore is the unprivileged control plane behind the native
// desktop apps (SwiftUI on macOS, WinUI 3 on Windows, GTK4 on Linux). It takes
// over what the Electron main process did: talking to the hub, holding the
// session, and driving the privileged daemon over its local API.
//
// The daemon keeps every privileged concern (TUN, routes, DNS, kill switch,
// transports). This package never touches a network interface or a firewall
// rule, as the Electron main process never did.
//
// Every front end reaches the core the same way: a method name plus JSON in,
// JSON out (Core.Call), and a pull-based event queue (Core.NextEvent). Linux
// links the package directly. Windows and macOS reach it through the C ABI in
// daemon/cmd/pangeacore. A shape that cannot cross JSON cannot cross the C ABI
// either, so keep every method's arguments and result JSON-encodable.
package desktopcore
