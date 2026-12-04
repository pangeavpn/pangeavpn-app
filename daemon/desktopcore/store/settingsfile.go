package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/settingsFile.ts.

// SettingsPaths says where settings live.
type SettingsPaths struct {
	// Primary is where settings are read from first and always written back to.
	Primary string
	// Legacy is a copy an older build left in the daemon's directory, or ""
	// when there is none (null in TS).
	Legacy string
}

// emptySettings is the {} every fallback returns.
var emptySettings = json.RawMessage(`{}`)

// errorCodeForLog is settingsFile.ts errorCode: the fs code, else the error's
// name ("SyntaxError" for JSON), else "unknown".
func errorCodeForLog(err error) string {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) || errors.Is(err, errInvalidJSON) {
		return "SyntaxError"
	}
	if code := NodeErrorCode(err); code != "" {
		return code
	}
	return "Error"
}

var errInvalidJSON = errors.New("invalid JSON")

// parseJSONText is JSON.parse over a file read as UTF-8: invalid bytes read
// as U+FFFD, and the value comes back verbatim.
func parseJSONText(raw []byte) (json.RawMessage, error) {
	text := []byte(clientkit.DecodeUTF8Lossy(raw))
	if !json.Valid(text) {
		return nil, errInvalidJSON
	}
	return json.RawMessage(bytes.TrimSpace(text)), nil
}

func readLegacySettings(legacyPath string) json.RawMessage {
	if legacyPath == "" {
		return emptySettings
	}
	raw, err := os.ReadFile(legacyPath)
	if err == nil {
		var parsed json.RawMessage
		if parsed, err = parseJSONText(raw); err == nil {
			return parsed
		}
	}
	if !isMissingFile(err) {
		log.Printf("Could not migrate the settings left in the old state directory: %s", errorCodeForLog(err))
	}
	return emptySettings
}

// ReadSettings returns settings.json's value as written (JSON.parse's
// result in TS), falling back to the legacy copy only when the primary is
// missing. An unreadable primary is an error, never "no settings".
func ReadSettings(paths SettingsPaths) (json.RawMessage, error) {
	raw, err := os.ReadFile(paths.Primary)
	if err != nil {
		// Anything but ENOENT is a file we could not read, and the caller's
		// write-back would replace every setting in it with a default.
		if !isMissingFile(err) {
			return nil, err
		}
		return readLegacySettings(paths.Legacy), nil
	}

	parsed, err := parseJSONText(raw)
	if err != nil {
		// Corrupt, not missing: keep it rather than let the write-back erase it.
		log.Printf("settings.json is corrupt; preserving it as .corrupt and starting fresh: %s", errorCodeForLog(err))
		_ = os.Rename(paths.Primary, fmt.Sprintf("%s.corrupt-%d", paths.Primary, time.Now().UnixMilli()))
		return emptySettings, nil
	}
	return parsed, nil
}

// WriteSettings writes JSON.stringify(settings, null, 2) to primary. Values
// are what clientkit.StringifyJSON takes; *clientkit.OrderedJSObject keeps
// the key order a TS object would have had.
func WriteSettings(primary string, settings any) error {
	if err := os.MkdirAll(filepath.Dir(primary), 0o700); err != nil {
		return err
	}
	compact, ok := clientkit.StringifyJSON(settings)
	if !ok {
		return errors.New(`The "data" argument must be of type string or an instance of Buffer, TypedArray, or DataView. Received undefined`)
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, []byte(compact), "", "  "); err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.tmp-%d-%d", primary, os.Getpid(), time.Now().UnixMilli())
	// Write-then-rename: a crash or power loss mid-write leaves the old file
	// intact instead of a truncated one, since rename is atomic on both OSes.
	if err := os.WriteFile(tmpPath, indented.Bytes(), 0o666); err != nil {
		return err
	}
	return os.Rename(tmpPath, primary)
}
