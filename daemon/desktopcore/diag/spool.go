package diag

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/diagnosticsSpool.ts.

const spoolKeep = 5

var spoolStampChars = clientkit.MustCompileJS(`[:.]`, "g")

// SpoolDiagnostics writes the report beside the logs before it is uploaded:
// a hub that never answers then costs an attachment, not the evidence the
// report was built for. It keeps the newest five and returns the file written.
func SpoolDiagnostics(payload *Payload, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	stamp := spoolStampChars.Replace(payload.CreatedAt, "-")
	file := filepath.Join(dir, "diagnostics-"+stamp+".json")
	// JSON.stringify(payload, null, 2): Payload's field order is the TS object's.
	text, _ := clientkit.JSONStringify(payload, "  ")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var kept []string
	for _, entry := range entries {
		if name := entry.Name(); strings.HasPrefix(name, "diagnostics-") && strings.HasSuffix(name, ".json") {
			kept = append(kept, name)
		}
	}
	// Array.prototype.sort compares UTF-16 code units.
	slices.SortFunc(kept, func(a, b string) int { return slices.Compare(clientkit.JSUnits(a), clientkit.JSUnits(b)) })
	for _, name := range kept[:max(0, len(kept)-spoolKeep)] {
		// fs.rm with force: a file already gone is fine.
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return file, nil
}
