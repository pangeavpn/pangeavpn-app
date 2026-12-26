package diag

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/diagnosticsReport.ts.

const (
	// SectionMaxBytes is the tail kept per log file. The frontend sink rolls
	// at 512kb, so 64kb is a few thousand recent lines: enough for one failed
	// session, small enough to post.
	SectionMaxBytes = 64 * 1024
	// TotalMaxBytes: the hub body limit is 1mb and JSON escaping inflates
	// text, so half is the cap.
	TotalMaxBytes         = 512 * 1024
	maxNoteChars          = 500
	crashSectionMaxBytes  = 16 * 1024
	noteScanChars         = 2000
	redactedHead          = "[redacted:"
	maxCrashEntries       = 40
	cappedSectionMinBytes = 256
)

// Section is DiagnosticsSection.
type Section struct {
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
	Text  string `json:"text"`
}

// Payload is DiagnosticsPayload. Field order is the TS object's own: the
// note is added after the sections, so JSON.stringify puts it last.
type Payload struct {
	AppVersion string    `json:"appVersion"`
	Platform   string    `json:"platform"`
	Arch       string    `json:"arch"`
	OSRelease  string    `json:"osRelease"`
	CreatedAt  string    `json:"createdAt"`
	Sections   []Section `json:"sections"`
	Note       string    `json:"note,omitempty"`
}

// RingEntry is DaemonRingEntry.
type RingEntry struct {
	TS     float64 `json:"ts"`
	Level  string  `json:"level"`
	Source string  `json:"source"`
	Msg    string  `json:"msg"`
}

// Sources is DiagnosticsSources. A nil callback is an absent one.
type Sources struct {
	AppVersion    string
	Platform      string
	Arch          string
	OSRelease     string
	LogDir        string
	AppSupportDir string
	CrashDumpsDir string
	LogFileName   string
	// DaemonRing is the daemon's in-memory log ring, fetched over its API: it
	// covers this boot only, and dies with the process.
	DaemonRing func(ctx context.Context) ([]RingEntry, error)
	// DaemonFileLog is the daemon's own log file, read by the daemon: a
	// service install's file is admin-only here, so this is the only way a
	// report carries pre-boot history.
	DaemonFileLog func(ctx context.Context) ([]RingEntry, error)
	// DaemonCrashLog is the daemon's raw stderr log, which is where a panic or
	// fatal fault lands.
	DaemonCrashLog func(ctx context.Context) (string, error)
	// DaemonStatus is GET /status: build identity, process start and the
	// session's transport state. Any value JSONStringify takes (the daemon's
	// raw reply as json.RawMessage keeps its key order).
	DaemonStatus func(ctx context.Context) (any, error)
	// HostSnapshot lists security products, VPN services, adapters and
	// firewall profiles: where a probe reply can vanish outside anything the
	// daemon itself can log.
	HostSnapshot func(ctx context.Context) (string, error)
	// CoreCrashLogs adds what the Go runtime printed when the app's core
	// last crashed (CoreCrashLogName in LogDir, and the run before it). The
	// Electron app had no such file; its report had Crashpad's dumps.
	CoreCrashLogs bool
	// ShellLogPath adds the shell's own log (ShellLogName): what the native
	// window layer logged, which the core's log does not hold.
	ShellLogPath string
	// NetworkSurvey is the daemon's survey of how this network treats each
	// name our routes dial.
	NetworkSurvey func(ctx context.Context) (string, error)
	Note          *string
	// NowMs is the report's time in Unix milliseconds; nil means now.
	NowMs *float64
}

// FormatDaemonRing is formatDaemonRing. It fails as toISOString does on a
// timestamp no Date can hold.
func FormatDaemonRing(entries []RingEntry) (string, error) {
	lines := make([]string, len(entries))
	for i, entry := range entries {
		ts, err := clientkit.JSDateISO(entry.TS)
		if err != nil {
			return "", err
		}
		lines[i] = fmt.Sprintf("%s [%s] [%s] %s", ts, entry.Level, entry.Source, entry.Msg)
	}
	return strings.Join(lines, "\n"), nil
}

func tailText(text string, maxBytes int) string {
	size := len(text)
	if size <= maxBytes {
		return text
	}
	kept := dropPartialLine(clientkit.JSDecodeUTF8([]byte(text)[size-maxBytes:]))
	return fmt.Sprintf("[...truncated, showing last %d bytes of %d]\n%s", len(kept), size, kept)
}

// dropPartialLine drops what a cut left of the first line: half a secret is no
// longer a shape the redactor knows.
func dropPartialLine(tail string) string {
	if i := strings.IndexByte(tail, '\n'); i >= 0 && i+1 < len(tail) {
		return tail[i+1:]
	}
	return tail
}

func newSection(name, text string) Section {
	return Section{Name: name, Bytes: len(text), Text: text}
}

func daemonRingSection(ctx context.Context, fetchRing func(context.Context) ([]RingEntry, error)) Section {
	name := "daemon-ring"
	if fetchRing == nil {
		return newSection(name, fmt.Sprintf("<%s not collected on this platform>", name))
	}
	unavailable := func(err error) Section {
		return newSection(name, fmt.Sprintf("<%s unavailable: %s>", name, RedactDiagnostics(err.Error())))
	}
	ring, err := fetchRing(ctx)
	if err != nil {
		return unavailable(err)
	}
	if len(ring) == 0 {
		return newSection(name, fmt.Sprintf("<%s empty>", name))
	}
	formatted, err := FormatDaemonRing(ring)
	if err != nil {
		return unavailable(err)
	}
	return newSection(name, RedactDiagnostics(tailText(formatted, SectionMaxBytes)))
}

func entriesSection(name string, entries []RingEntry) (Section, error) {
	if len(entries) == 0 {
		return newSection(name, fmt.Sprintf("<%s empty>", name)), nil
	}
	formatted, err := FormatDaemonRing(entries)
	if err != nil {
		return Section{}, err
	}
	return newSection(name, RedactDiagnostics(tailText(formatted, SectionMaxBytes))), nil
}

func textSection(name, text string, maxBytes int) Section {
	return newSection(name, RedactDiagnostics(tailText(text, maxBytes)))
}

var errUnreadable = errors.New("unreadable")

func daemonLogSection(ctx context.Context, sources Sources) Section {
	name := "daemon.log"
	if sources.DaemonFileLog != nil {
		if entries, err := sources.DaemonFileLog(ctx); err == nil {
			if section, err := entriesSection(name, entries); err == nil {
				return section
			}
		}
		// An older daemon has no /logs/file; the files below still may.
	}
	// The service daemon writes under logs/, where this process is usually denied;
	// the flat path is only the desktop-spawned daemon's stderr.
	candidates := []string{
		filepath.Join(sources.AppSupportDir, "logs", name),
		filepath.Join(sources.AppSupportDir, name),
	}
	var failure error
	for _, candidate := range candidates {
		text, err := readTail(candidate, SectionMaxBytes)
		if err == nil {
			return textSection(name, text, SectionMaxBytes)
		}
		if failure == nil {
			failure = err
		}
	}
	if failure == nil {
		failure = errUnreadable
	}
	return newSection(name, fmt.Sprintf("<%s %s>", name, describeError(failure)))
}

func daemonCrashSection(ctx context.Context, sources Sources) Section {
	name := "daemon-crash.log"
	const missing = "<no daemon crash log>"
	var failure error
	if sources.DaemonCrashLog != nil {
		raw, err := sources.DaemonCrashLog(ctx)
		if err == nil {
			if clientkit.JSTrim(raw) != "" {
				return textSection(name, raw, crashSectionMaxBytes)
			}
			return newSection(name, missing)
		}
		failure = err
	}
	raw, err := readTail(filepath.Join(sources.AppSupportDir, "logs", name), crashSectionMaxBytes)
	if err == nil {
		if clientkit.JSTrim(raw) != "" {
			return textSection(name, raw, crashSectionMaxBytes)
		}
		return newSection(name, missing)
	}
	if failure == nil {
		failure = err
	}
	if code, ok := errorCode(failure); ok && code == "ENOENT" {
		return newSection(name, missing)
	}
	return newSection(name, fmt.Sprintf("<%s %s>", name, describeError(failure)))
}

// errStringifyUndefined is the TypeError Buffer.byteLength throws when
// JSON.stringify gave back undefined.
var errStringifyUndefined = errors.New(`The "string" argument must be of type string or an instance of Buffer or ArrayBuffer. Received undefined`)

func daemonStatusSection(ctx context.Context, status func(context.Context) (any, error)) Section {
	name := "daemon-status"
	if status == nil {
		return newSection(name, fmt.Sprintf("<%s not collected>", name))
	}
	value, err := status(ctx)
	if err == nil {
		text, ok := clientkit.JSONStringify(value, "  ")
		if ok {
			return textSection(name, text, SectionMaxBytes)
		}
		err = errStringifyUndefined
	}
	return newSection(name, fmt.Sprintf("<%s unavailable: %s>", name, RedactDiagnostics(err.Error())))
}

func hostSection(ctx context.Context, snapshot func(context.Context) (string, error)) Section {
	name := "host"
	if snapshot == nil {
		return newSection(name, fmt.Sprintf("<%s not collected on this platform>", name))
	}
	text, err := snapshot(ctx)
	if err != nil {
		return newSection(name, fmt.Sprintf("<%s unavailable: %s>", name, RedactDiagnostics(err.Error())))
	}
	return newSection(name, RedactDiagnostics(tailText(text, SectionMaxBytes)))
}

func surveySection(ctx context.Context, survey func(context.Context) (string, error)) Section {
	name := "survey"
	if survey == nil {
		return newSection(name, fmt.Sprintf("<%s not run>", name))
	}
	text, err := survey(ctx)
	if err != nil {
		return newSection(name, fmt.Sprintf("<%s unavailable: %s>", name, RedactDiagnostics(err.Error())))
	}
	return newSection(name, RedactDiagnostics(tailText(text, SectionMaxBytes)))
}

func describeError(err error) string {
	code, _ := errorCode(err)
	switch code {
	case "":
		return "unreadable"
	case "ENOENT":
		return "not present"
	case "EACCES", "EPERM":
		return "unreadable (permission denied; this directory is owned by the elevated daemon)"
	}
	return fmt.Sprintf("unreadable (%s)", code)
}

// readTail reads the last maxBytes of a file, decoded as Node decodes UTF-8.
func readTail(filePath string, maxBytes int64) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()
	length := min(size, maxBytes)
	buffer := make([]byte, length)
	// A short read leaves the rest zeroed, as Node's handle.read does.
	if _, err := f.ReadAt(buffer, size-length); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	text := clientkit.JSDecodeUTF8(buffer)
	if size > length {
		text = dropPartialLine(text)
		return fmt.Sprintf("[...truncated, showing last %d bytes of %d]\n%s", len(text), size, text), nil
	}
	return text, nil
}

func fileSection(name, filePath string) Section {
	text, err := readTail(filePath, SectionMaxBytes)
	if err != nil {
		return newSection(name, fmt.Sprintf("<%s %s>", name, describeError(err)))
	}
	return newSection(name, RedactDiagnostics(text))
}

// ShellLogName is the log each native shell keeps of itself.
const ShellLogName = "ui.log"

// CoreCrashLogName is where the Go runtime writes a crash of the app's core
// (an unrecovered panic, a fatal error), beside the app's log.
const CoreCrashLogName = "core-crash.log"

// coreCrashSection is the trace of this run's crash, if it is being sent from
// a run that somehow survived one, and of the last run that crashed, with
// when. Addresses in a trace are redacted like any log's.
func coreCrashSection(logDir string) Section {
	name := "core-crash"
	var parts []string
	for _, file := range []string{CoreCrashLogName, CoreCrashLogName + ".1"} {
		full := filepath.Join(logDir, file)
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		text, err := readTail(full, SectionMaxBytes/2)
		if err != nil {
			parts = append(parts, fmt.Sprintf("<%s %s>", file, describeError(err)))
			continue
		}
		when, _ := clientkit.JSDateISO(nodeStatMs(info.ModTime()))
		parts = append(parts, fmt.Sprintf("%s, written %s:\n%s", file, when, RedactDiagnostics(text)))
	}
	if len(parts) == 0 {
		return newSection(name, "<no core crash recorded>")
	}
	return newSection(name, strings.Join(parts, "\n\n"))
}

// crashSection lists names, sizes and times only. A minidump is an
// unredactable memory image.
func crashSection(dir string) Section {
	name := "crash-dumps"
	d, err := os.Open(dir)
	if err != nil {
		return newSection(name, fmt.Sprintf("<%s %s>", name, describeError(err)))
	}
	// Directory order, as readdir returns it (os.ReadDir would sort).
	entries, err := d.ReadDir(-1)
	if info, statErr := d.Stat(); statErr == nil && !info.IsDir() {
		// readdir on a file is ENOTDIR in Node on every platform; Go's
		// Windows error for it reads as a missing path.
		err = codedError{"ENOTDIR"}
	}
	d.Close()
	if err != nil {
		return newSection(name, fmt.Sprintf("<%s %s>", name, describeError(err)))
	}
	var lines []string
	files := 0
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		if files++; files > maxCrashEntries {
			break
		}
		info, err := os.Stat(filepath.Join(dir, entry.Name()))
		if err != nil {
			lines = append(lines, fmt.Sprintf("%s\t<%s>", entry.Name(), describeError(err)))
			continue
		}
		mtime, _ := clientkit.JSDateISO(nodeStatMs(info.ModTime()))
		lines = append(lines, fmt.Sprintf("%s\t%d bytes\t%s", entry.Name(), info.Size(), mtime))
	}
	if files == 0 {
		return newSection(name, "<no crash dumps>")
	}
	return newSection(name, strings.Join(lines, "\n"))
}

// nodeStatMs is the millisecond time Node puts in a Stats Date:
// Math.round(sec * 1e3 + nsec / 1e6), in doubles.
func nodeStatMs(t time.Time) float64 {
	return math.Floor(float64(t.Unix())*1e3 + float64(t.Nanosecond())/1e6 + 0.5)
}

// codedError is an error with only a Node error code.
type codedError struct{ code string }

func (e codedError) Error() string          { return e.code }
func (e codedError) JSCode() (string, bool) { return e.code, true }

func capTotal(sections []Section, budget int) []Section {
	remaining := budget
	out := make([]Section, len(sections))
	for i, section := range sections {
		if section.Bytes <= remaining {
			remaining -= section.Bytes
			out[i] = section
			continue
		}
		if remaining < cappedSectionMinBytes {
			remaining = 0
			out[i] = newSection(section.Name, fmt.Sprintf("<%s omitted: payload size limit reached>", section.Name))
			continue
		}
		kept := clientkit.JSDecodeUTF8([]byte(section.Text)[section.Bytes-remaining:])
		remaining = 0
		out[i] = newSection(section.Name, "[...truncated to fit the report]\n"+kept)
	}
	return out
}

// NormalizeNote redacts the whole note before keeping its first 500 code
// points, so a cut never leaves part of a secret behind. ok is false where
// the TS returns undefined.
func NormalizeNote(note string) (string, bool) {
	trimmed := clientkit.JSTrim(note)
	if trimmed == "" {
		return "", false
	}
	// Anything past the scan window is dropped before the cut anyway, and bounding it keeps
	// the email rule (quadratic on long runs) cheap whatever length reaches the handler.
	points := []rune(trimmed)
	if len(points) > noteScanChars {
		points = points[:noteScanChars]
	}
	redacted := RedactDiagnostics(string(points))
	cut := []rune(redacted)
	if len(cut) <= maxNoteChars {
		return redacted, true
	}
	out := clientkit.JSTrimEnd(dropCutMarker(string(cut[:maxNoteChars])))
	return out, out != ""
}

// dropCutMarker removes a [redacted:...] marker the cut ran through.
func dropCutMarker(cut string) string {
	open := strings.LastIndex(cut, "[")
	if open < 0 || strings.Contains(cut[open:], "]") {
		return cut
	}
	tail := cut[open:]
	if strings.HasPrefix(tail, redactedHead) || strings.HasPrefix(redactedHead, tail) {
		return cut[:open]
	}
	return cut
}

// CollectDiagnostics is collectDiagnostics. It fails only where the TS
// rejects: on a report time no Date can hold.
func CollectDiagnostics(ctx context.Context, sources Sources) (*Payload, error) {
	// Small and hard-won sections come first: capTotal truncates from the end, and
	// a log file is the cheapest thing to lose.
	sections := []Section{
		daemonStatusSection(ctx, sources.DaemonStatus),
		hostSection(ctx, sources.HostSnapshot),
		surveySection(ctx, sources.NetworkSurvey),
		daemonRingSection(ctx, sources.DaemonRing),
		daemonLogSection(ctx, sources),
		daemonCrashSection(ctx, sources),
		fileSection("daemon-elevated.log", filepath.Join(sources.AppSupportDir, "daemon-elevated.log")),
		fileSection("app.log", filepath.Join(sources.LogDir, sources.LogFileName)),
		fileSection("app.log.1", filepath.Join(sources.LogDir, sources.LogFileName+".1")),
		crashSection(sources.CrashDumpsDir),
	}
	if sources.ShellLogPath != "" {
		sections = append(sections, fileSection(ShellLogName, sources.ShellLogPath))
	}
	if sources.CoreCrashLogs {
		sections = append(sections, coreCrashSection(sources.LogDir))
	}

	now := float64(time.Now().UnixMilli())
	if sources.NowMs != nil {
		now = *sources.NowMs
	}
	createdAt, err := clientkit.JSDateISO(now)
	if err != nil {
		return nil, err
	}
	payload := &Payload{
		AppVersion: sources.AppVersion,
		Platform:   sources.Platform,
		Arch:       sources.Arch,
		OSRelease:  sources.OSRelease,
		CreatedAt:  createdAt,
		Sections:   capTotal(sections, TotalMaxBytes),
	}
	note := ""
	if sources.Note != nil {
		note = *sources.Note
	}
	if n, ok := NormalizeNote(note); ok {
		payload.Note = n
	}
	return payload, nil
}
