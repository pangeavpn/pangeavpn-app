// Command pangeacore exposes desktopcore through a C ABI, for the native
// front ends that cannot link Go directly: the WinUI 3 app loads it as
// pangeacore.dll (-buildmode=c-shared), the SwiftUI app links it as
// libpangeacore.a (-buildmode=c-archive). Linux's GTK app imports
// desktopcore as a Go package and does not use this.
//
// The ABI is deliberately four functions over UTF-8 JSON strings. Every
// string this library returns is allocated with malloc and must go back
// through PangeaCoreFree; NULL is never an error reply, only "no event".
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"sync"
	"time"
	"unsafe"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

var (
	coreMu sync.Mutex
	core   *desktopcore.Core
)

func current() *desktopcore.Core {
	coreMu.Lock()
	defer coreMu.Unlock()
	if core == nil {
		core = desktopcore.New(desktopcore.Options{})
	}
	return core
}

// PangeaCoreInit creates the core with the app's version string. Calling it
// again replaces the core; calling anything else first creates one with
// defaults. version may be NULL.
//
//export PangeaCoreInit
func PangeaCoreInit(version *C.char) {
	v := ""
	if version != nil {
		v = C.GoString(version)
	}
	coreMu.Lock()
	defer coreMu.Unlock()
	if core != nil {
		core.Close()
	}
	core = desktopcore.New(desktopcore.Options{Version: v})
}

// PangeaCoreCall runs a method and returns its JSON reply envelope. It blocks
// for the method's duration: never call it on a UI thread. args may be NULL.
//
//export PangeaCoreCall
func PangeaCoreCall(method *C.char, args *C.char) *C.char {
	if method == nil {
		return C.CString(`{"ok":false,"error":{"code":"bad_arguments","message":"method is NULL"}}`)
	}
	var in []byte
	if args != nil {
		in = []byte(C.GoString(args))
	}
	return C.CString(string(current().Call(C.GoString(method), in)))
}

// PangeaCoreNextEvent waits up to timeoutMs for the next event and returns it
// as JSON, or NULL on timeout. Drain it from one background thread.
//
//export PangeaCoreNextEvent
func PangeaCoreNextEvent(timeoutMs C.int) *C.char {
	ev := current().NextEvent(time.Duration(timeoutMs) * time.Millisecond)
	if ev == nil {
		return nil
	}
	return C.CString(string(ev))
}

// PangeaCoreFree releases a string this library returned. NULL is a no-op.
//
//export PangeaCoreFree
func PangeaCoreFree(p *C.char) {
	if p != nil {
		C.free(unsafe.Pointer(p))
	}
}

// PangeaCoreShutdown stops background work before the app exits.
//
//export PangeaCoreShutdown
func PangeaCoreShutdown() {
	coreMu.Lock()
	defer coreMu.Unlock()
	if core != nil {
		core.Close()
		core = nil
	}
}

func main() {}
