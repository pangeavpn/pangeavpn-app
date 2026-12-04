//go:build windows

package diag

import "syscall"

// errnoName is the code Node (libuv's uv_translate_sys_error) gives an fs
// error with this Windows error number.
func errnoName(errno syscall.Errno) (string, bool) {
	name, ok := map[syscall.Errno]string{
		1:    "EISDIR",       // ERROR_INVALID_FUNCTION
		2:    "ENOENT",       // ERROR_FILE_NOT_FOUND
		3:    "ENOENT",       // ERROR_PATH_NOT_FOUND
		4:    "EMFILE",       // ERROR_TOO_MANY_OPEN_FILES
		5:    "EPERM",        // ERROR_ACCESS_DENIED
		15:   "ENOENT",       // ERROR_INVALID_DRIVE
		21:   "EAGAIN",       // ERROR_NOT_READY
		32:   "EBUSY",        // ERROR_SHARING_VIOLATION
		33:   "EBUSY",        // ERROR_LOCK_VIOLATION
		80:   "EEXIST",       // ERROR_FILE_EXISTS
		87:   "EINVAL",       // ERROR_INVALID_PARAMETER
		112:  "ENOSPC",       // ERROR_DISK_FULL
		123:  "ENOENT",       // ERROR_INVALID_NAME
		161:  "ENOENT",       // ERROR_BAD_PATHNAME
		183:  "EEXIST",       // ERROR_ALREADY_EXISTS
		206:  "ENAMETOOLONG", // ERROR_FILENAME_EXCED_RANGE
		267:  "ENOTDIR",      // ERROR_DIRECTORY
		1920: "EACCES",       // ERROR_CANT_ACCESS_FILE
		1921: "ELOOP",        // ERROR_CANT_RESOLVE_FILENAME
	}[errno]
	return name, ok
}
