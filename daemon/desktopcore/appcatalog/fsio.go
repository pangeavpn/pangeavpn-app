package appcatalog

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// The file and process I/O of appCatalog.ts, below createAppCatalog.

const (
	maxTextBytes        = 256 * 1024
	maxSVGBytes         = 256 * 1024
	maxWalkFiles        = 5000
	maxIconKeys         = 64
	describeScanWait    = 3000 * time.Millisecond
	regQueryTimeout     = 3000 * time.Millisecond
	regQueryMaxBuffer   = 64 * 1024
	executableHeadBytes = 16
)

// FS is node:fs/promises as the catalog uses it. OSFS is the real one; a
// test can root it elsewhere, so the macOS and Linux scans (which start at
// fixed paths such as /Applications) run on any machine.
type FS interface {
	// Stat is fs.stat: symlinks followed.
	Stat(name string) (fs.FileInfo, error)
	// ReadDir is fs.readdir(name, {withFileTypes: true}): entries in the
	// order the directory holds them (os.ReadDir would sort them).
	ReadDir(name string) ([]fs.DirEntry, error)
	// Open is fs.open(name, "r"), or with nonblock O_RDONLY|O_NONBLOCK so a
	// FIFO cannot hang the read.
	Open(name string, nonblock bool) (fs.File, error)
	// Realpath is fs.realpath (libuv's uv_fs_realpath).
	Realpath(name string) (string, error)
}

// OSFS is the machine's own filesystem.
type OSFS struct{}

// Stat implements FS.
func (OSFS) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }

// ReadDir implements FS.
func (OSFS) ReadDir(name string) ([]fs.DirEntry, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// Open implements FS.
func (OSFS) Open(name string, nonblock bool) (fs.File, error) {
	flag := os.O_RDONLY
	if nonblock {
		flag |= oNonblock
	}
	return os.OpenFile(name, flag, 0)
}

// Realpath implements FS.
func (OSFS) Realpath(name string) (string, error) { return realpath(name) }

func (c *AppCatalog) exists(target string) bool {
	_, err := c.fs.Stat(target)
	return err == nil
}

// readText is the file as UTF-8 text; ok is false when it cannot be read or
// is over maxTextBytes.
func (c *AppCatalog) readText(file string) (string, bool) {
	handle, err := c.fs.Open(file, false)
	if err != nil {
		return "", false
	}
	defer handle.Close()
	info, err := handle.Stat()
	if err != nil || info.Size() > maxTextBytes {
		return "", false
	}
	data, err := io.ReadAll(handle)
	if err != nil {
		return "", false
	}
	return clientkit.JSDecodeUTF8(data), true
}

// readTextOr is (await readText(file)) ?? "".
func (c *AppCatalog) readTextOr(file string) string {
	text, _ := c.readText(file)
	return text
}

// readHead classifies the file's first 16 bytes; "" (TS null) when it
// cannot be read.
func (c *AppCatalog) readHead(file string) ExecutableHead {
	handle, err := c.fs.Open(file, false)
	if err != nil {
		return ""
	}
	defer handle.Close()
	buffer := make([]byte, executableHeadBytes)
	n, err := io.ReadFull(handle, buffer)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ""
	}
	return ClassifyExecutableHead(buffer[:n])
}

// listNames is fs.readdir(dir), [] when it fails.
func (c *AppCatalog) listNames(dir string) []string {
	entries, err := c.fs.ReadDir(dir)
	if err != nil {
		return []string{}
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

// walk collects files under root ending in one of extensions, at most
// maxWalkFiles of them, descending depth more levels.
func (c *AppCatalog) walk(root string, extensions []string, depth int, out *[]string) {
	entries, err := c.fs.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if len(*out) >= maxWalkFiles {
			break
		}
		full := c.join(root, entry.Name())
		if entry.IsDir() {
			if depth > 0 {
				c.walk(full, extensions, depth-1, out)
			}
			continue
		}
		lower := clientkit.JSToLower(entry.Name())
		for _, ext := range extensions {
			if strings.HasSuffix(lower, ext) {
				*out = append(*out, full)
				break
			}
		}
	}
}

// join is path.join, which in the TS was the running platform's.
func (c *AppCatalog) join(parts ...string) string {
	if c.platform == "win32" {
		return clientkit.NodePathWin32Join(parts...)
	}
	return clientkit.NodePathPosixJoin(parts...)
}

// winProbe is the filesystem as deriveWinRule sees it; it never fails.
type winProbe struct{ c *AppCatalog }

func (p winProbe) Exists(path string) (bool, error)  { return p.c.exists(path), nil }
func (p winProbe) List(dir string) ([]string, error) { return p.c.listNames(dir), nil }

// realWinPath: libuv's realpath resolves junctions, 8.3 names and subst
// drives; a share it maps to UNC keeps the drive form. ok is false when the
// target does not resolve.
func (c *AppCatalog) realWinPath(target string) (string, bool) {
	raw := WinNormalize(target)
	real, err := c.fs.Realpath(raw)
	if err != nil {
		return "", false
	}
	if len(real) >= 3 && isASCIILetter(real[0]) && real[1] == ':' && real[2] == '\\' {
		return real, true
	}
	return raw, true
}

func (c *AppCatalog) realPosixPath(target string) (string, bool) {
	real, err := c.fs.Realpath(target)
	if err != nil {
		return "", false
	}
	return real, true
}

// realPosixPathOr is (await realPosixPath(target)) ?? target.
func (c *AppCatalog) realPosixPathOr(target string) string {
	if real, ok := c.realPosixPath(target); ok {
		return real
	}
	return target
}

// regSteamPath asks the registry where Steam lives.
func (c *AppCatalog) regSteamPath(env WinEnv) (string, bool) {
	reg := clientkit.NodePathWin32Join(env.SystemRoot, "System32", "reg.exe")
	stdout, err := c.deps.ExecFile(reg, []string{"query", `HKCU\Software\Valve\Steam`, "/v", "SteamPath"}, regQueryTimeout, regQueryMaxBuffer)
	if err != nil {
		return "", false
	}
	return ParseRegSteamPath(stdout)
}

// largestExeIn is the biggest .exe directly in dir, the likeliest to carry
// a game's icon; ok is false for none.
func (c *AppCatalog) largestExeIn(dir string) (string, bool) {
	best := ""
	var bestSize int64
	found := false
	for _, name := range c.listNames(dir) {
		if !strings.HasSuffix(clientkit.JSToLower(name), ".exe") {
			continue
		}
		file := c.join(dir, name)
		info, err := c.fs.Stat(file)
		if err == nil && (!found || info.Size() > bestSize) {
			best, bestSize, found = file, info.Size(), true
		}
	}
	return best, found
}

// readSmallFile: one handle for the type check and a capped read, so a file
// swapped or grown after a stat can't slip past. nil when the file is not a
// regular one, cannot be read or holds more than max bytes.
func (c *AppCatalog) readSmallFile(file string, max int) []byte {
	handle, err := c.fs.Open(file, true)
	if err != nil {
		return nil
	}
	defer handle.Close()
	info, err := handle.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	buf := make([]byte, max+1)
	n, err := io.ReadFull(handle, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	if n > max {
		return nil
	}
	return buf[:n]
}

// errMaxBuffer is execFile's "stdout maxBuffer length exceeded".
var errMaxBuffer = errors.New("maxBuffer length exceeded")

// cappedBuffer collects output up to max bytes and calls over past that.
type cappedBuffer struct {
	buf      bytes.Buffer
	max      int
	exceeded bool
	over     func()
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.exceeded = true
		b.over()
		return 0, errMaxBuffer
	}
	return b.buf.Write(p)
}

// execFile is child_process.execFile(file, args, {windowsHide: true,
// timeout, maxBuffer}): stdout decoded as UTF-8, an error when the program
// fails, runs past timeout (it is killed) or writes more than maxBuffer bytes
// to either stream.
func execFile(file string, args []string, timeout time.Duration, maxBuffer int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, args...)
	hideWindow(cmd)
	stdout := &cappedBuffer{max: maxBuffer, over: cancel}
	stderr := &cappedBuffer{max: maxBuffer, over: cancel}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if stdout.exceeded || stderr.exceeded {
		return "", errMaxBuffer
	}
	if err != nil {
		return "", err
	}
	return clientkit.JSDecodeUTF8(stdout.buf.Bytes()), nil
}
