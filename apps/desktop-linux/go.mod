module github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux

go 1.26.10

toolchain go1.26.12

// The control plane lives in the daemon module; link the checkout, not a tag.
replace github.com/pangeavpn/pangeavpn-desktop/daemon => ../../daemon

require (
	github.com/diamondburned/gotk4-adwaita/pkg v0.0.0-20261031204147-41c057c79b39
	github.com/diamondburned/gotk4/pkg v0.4.2-0.20261031093702-169e0f82bca8
	github.com/godbus/dbus/v5 v5.2.4
	github.com/pangeavpn/pangeavpn-desktop/daemon v0.0.0-00010101000000-000000000000
)

require (
	github.com/golang/snappy v0.0.0-20180518054509-2e65f85255db // indirect
	github.com/syndtr/goleveldb v1.0.0 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)
