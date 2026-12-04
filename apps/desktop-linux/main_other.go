//go:build !linux

package main

import (
	"fmt"
	"os"
)

// The GTK shell builds on Linux only; elsewhere the module still vets and
// tests its GTK-free packages.
func main() {
	fmt.Fprintln(os.Stderr, "pangeavpn: the GTK shell runs on Linux")
	os.Exit(1)
}
