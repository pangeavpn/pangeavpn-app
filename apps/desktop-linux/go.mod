module github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux

go 1.26.10

// The control plane lives in the daemon module; link the checkout, not a tag.
replace github.com/pangeavpn/pangeavpn-desktop/daemon => ../../daemon

require github.com/pangeavpn/pangeavpn-desktop/daemon v0.0.0-00010101000000-000000000000

require (
	github.com/godbus/dbus/v5 v5.2.4 // indirect
	github.com/golang/snappy v0.0.0-20180518054509-2e65f85255db // indirect
	github.com/syndtr/goleveldb v1.0.0 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)
