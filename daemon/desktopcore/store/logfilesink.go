package store

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A port of apps/desktop/src/main/logFileSink.ts.

// LogFileName is the app's log file in its log directory.
const LogFileName = "pangeavpn.log"

// No O_APPEND: Windows opens an appending file without the right to truncate it.
// logNoFollow (O_NOFOLLOW) refuses a symlink left in the log directory.
// Windows has no equivalent to ask for, so there it contributes nothing.
const (
	logOpenFlags = os.O_RDWR | os.O_CREATE | logNoFollow
	logRollFlags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC | logNoFollow
)

// DefaultLogMaxBytes caps the log file; one rollover (.1) is kept.
const DefaultLogMaxBytes = 512 * 1024

// LogLevel is "log", "warn" or "error".
type LogLevel string

const (
	LevelLog   LogLevel = "log"
	LevelWarn  LogLevel = "warn"
	LevelError LogLevel = "error"
)

// Sanitizer turns one logged value into redacted text that cannot forge a
// log line. It is logSanitize.ts sanitizeLog; the log writer has no
// default, so nothing reaches the file unsanitized.
type Sanitizer func(part any) string

// FormatLogLine is formatLogLine: an ISO timestamp, the level and the
// sanitized parts joined by spaces, one line.
func FormatLogLine(level LogLevel, parts []any, at time.Time, sanitize Sanitizer) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = sanitize(p)
	}
	return at.UTC().Format("2006-01-02T15:04:05.000Z") + " [" + string(level) + "] " + strings.Join(texts, " ") + "\n"
}

// LogWriter appends to a size-capped file, keeping one rollover. Write
// never fails: a logging failure must not take the app with it.
type LogWriter struct {
	mu       sync.Mutex
	dir      string
	file     string
	rolled   string
	maxBytes int64
	sanitize Sanitizer
	dirReady bool
	now      func() time.Time
}

// NewLogWriter is createLogWriter; TS's default maxBytes is
// DefaultLogMaxBytes. As in TS, a cap of 0 or less rolls on every write.
func NewLogWriter(dir string, maxBytes int64, sanitize Sanitizer) *LogWriter {
	file := filepath.Join(dir, LogFileName)
	return &LogWriter{dir: dir, file: file, rolled: file + ".1", maxBytes: maxBytes, sanitize: sanitize, now: time.Now}
}

// DirReady reports whether the directory has been created; once it has,
// later writes do not recreate it.
func (w *LogWriter) DirReady() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dirReady
}

// SetDirReady restores DirReady, for a writer rebuilt from saved state.
func (w *LogWriter) SetDirReady(ready bool) {
	w.mu.Lock()
	w.dirReady = ready
	w.mu.Unlock()
}

// Write logs one line. Errors are swallowed on purpose.
func (w *LogWriter) Write(level LogLevel, parts []any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.write(level, parts)
}

func (w *LogWriter) write(level LogLevel, parts []any) error {
	if !w.dirReady {
		if err := os.MkdirAll(w.dir, 0o777); err != nil {
			return err
		}
		w.dirReady = true
	}
	line := FormatLogLine(level, parts, w.now(), w.sanitize)
	f, err := os.OpenFile(w.file, logOpenFlags, 0o666)
	if err != nil {
		return err
	}
	defer f.Close()
	// Measured and rolled through the descriptor being written to, never the
	// path again, so nothing can swap the file for another one in between.
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	at := size
	if size > 0 && size+int64(len(line)) > w.maxBytes {
		if err := w.rollOver(f, size); err != nil {
			return err
		}
		at = 0
	}
	_, err = f.WriteAt([]byte(line), at)
	return err
}

// rollOver copies the open log's last maxBytes into the rollover file, then
// empties it in place.
func (w *LogWriter) rollOver(f *os.File, size int64) error {
	func() {
		// A locked or unwritable .1 costs the old lines, never the log itself.
		keep := min(size, w.maxBytes)
		if keep < 0 {
			return // Buffer.alloc throws on a negative size
		}
		kept := make([]byte, keep)
		n, err := f.ReadAt(kept, size-keep)
		if err != nil && err != io.EOF {
			return
		}
		out, err := os.OpenFile(w.rolled, logRollFlags, 0o666)
		if err != nil {
			return
		}
		defer out.Close()
		_, _ = out.Write(kept[:n])
	}()
	return f.Truncate(0)
}

// InstallConsoleFileSink is installConsoleFileSink for Go's standard
// logger, the native core's console: every line still goes where it went,
// and is also written to the log file at level "log". The returned
// function restores the previous output.
func InstallConsoleFileSink(dir string, maxBytes int64, sanitize Sanitizer) (restore func()) {
	w := NewLogWriter(dir, maxBytes, sanitize)
	original := log.Writer()
	log.SetOutput(teeWriter{original: original, file: w})
	return func() { log.SetOutput(original) }
}

type teeWriter struct {
	original io.Writer
	file     *LogWriter
}

func (t teeWriter) Write(p []byte) (int, error) {
	n, err := t.original.Write(p)
	t.file.Write(LevelLog, []any{strings.TrimSuffix(string(p), "\n")})
	return n, err
}
