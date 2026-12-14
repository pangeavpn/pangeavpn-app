//go:build linux

package gtkui

/*
#include <stddef.h>

// glibc's; weak, so a libc without it (musl) links and skips the trim.
int malloc_trim(size_t pad) __attribute__((weak));

static void pv_malloc_trim(void) {
	if (malloc_trim) malloc_trim(0);
}
*/
import "C"

import "runtime/debug"

// giveBackMemory returns to the system what the app has freed: Go's heap
// (a collection, then its free pages) and the C heap GTK allocates from,
// where glibc otherwise keeps freed pages for reuse: after start-up, half
// of that heap was free.
func giveBackMemory() {
	debug.FreeOSMemory()
	C.pv_malloc_trim()
}
