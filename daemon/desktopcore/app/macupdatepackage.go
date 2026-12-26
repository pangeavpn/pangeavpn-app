package app

import (
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/macUpdatePackage.ts: where a release's macOS installer
// lives and how to check a download against the release's SHA256SUMS.txt.

const (
	releaseDownloadBase = "https://github.com/pangeavpn/pangeavpn-app/releases/download"
	releaseTagBase      = "https://github.com/pangeavpn/pangeavpn-app/releases/tag"
)

// The version comes from the hub reply and ends up in a URL, so only plain
// semver gets through.
var safeVersion = clientkit.MustCompileJS(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)*)?$`, "")

var (
	checksumLineBreak = clientkit.MustCompileJS(`\r?\n`, "")
	checksumLine      = clientkit.MustCompileJS(`^([0-9a-fA-F]{64}) [ *](.+)$`, "")
)

// MacPackageAsset is a release's signed pkg and its checksum list.
type MacPackageAsset struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	ChecksumsURL string `json:"checksumsUrl"`
}

// IsReleasePageFor reports whether url is exactly the release page of version.
// The hub names the page the download button opens; anything else on github.com
// could be somebody else's release, or a direct download of their installer.
func IsReleasePageFor(url, version string) bool {
	plain := strings.TrimPrefix(clientkit.JSTrim(version), "v")
	return safeVersion.Test(plain) && url == releaseTagBase+"/v"+plain
}

// MacPackageAssetFor is the signed pkg for this Mac's architecture, as CI
// names and publishes it, or nil.
func MacPackageAssetFor(version, arch string) *MacPackageAsset {
	plain := strings.TrimPrefix(clientkit.JSTrim(version), "v")
	if !safeVersion.Test(plain) {
		return nil
	}
	if arch != "arm64" && arch != "x64" {
		return nil
	}
	name := "PangeaVPN-" + plain + "-" + arch + ".pkg"
	base := releaseDownloadBase + "/v" + plain
	return &MacPackageAsset{Name: name, URL: base + "/" + name, ChecksumsURL: base + "/SHA256SUMS.txt"}
}

// ExpectedDigest is the digest `sha256sum` recorded for name, lowercased.
func ExpectedDigest(checksums, name string) (string, bool) {
	for _, line := range checksumLineBreak.Split(checksums, -1) {
		m := checksumLine.Exec(clientkit.JSTrim(line))
		if m != nil && m.Groups[2] == name {
			// The group is ASCII hex, so ToLowerCase is plain lowering.
			return strings.ToLower(m.Groups[1]), true
		}
	}
	return "", false
}
