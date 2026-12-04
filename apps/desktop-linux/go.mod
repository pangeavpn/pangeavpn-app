module github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux

go 1.26.10

// The control plane lives in the daemon module; link the checkout, not a tag.
replace github.com/pangeavpn/pangeavpn-desktop/daemon => ../../daemon

require (
	github.com/diamondburned/gotk4-adwaita/pkg v0.0.0-20261031204147-41c057c79b39
	github.com/diamondburned/gotk4/pkg v0.4.2-0.20261031093702-169e0f82bca8
	github.com/pangeavpn/pangeavpn-desktop/daemon v0.0.0-00010101000000-000000000000
)

require golang.org/x/sync v0.25.0 // indirect
