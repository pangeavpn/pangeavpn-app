//go:build linux

package linuxos

import "syscall"

// prSetTHPDisable is prctl's PR_SET_THP_DISABLE.
const prSetTHPDisable = 41

// NoHugePages turns transparent huge pages off for the process. The app
// lives for days in the tray, and where THP is "always", the default in
// CachyOS's kernels, the kernel backs its heaps with 2 MiB pages and
// khugepaged fills out more of them over time, however little of each is
// in use: memory the app has freed and given back comes back resident.
// Programs the app starts inherit the setting; a browser it opens is
// usually running already.
func NoHugePages() error {
	if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetTHPDisable, 1, 0, 0, 0, 0); e != 0 {
		return e
	}
	return nil
}
