package app

import (
	"slices"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/updatePolicy.ts. Numbers are float64 because the TS
// computes with JS numbers: a core part past 2^53 rounds, and two parts
// that both overflow to Infinity compare as NaN, as they do there.

type parsedVersion struct {
	core       []float64
	prerelease []string
}

func parseVersion(v string) parsedVersion {
	v = strings.TrimPrefix(clientkit.JSTrim(v), "v")
	withoutBuild, _, _ := strings.Cut(v, "+")
	core, pre, hasDash := strings.Cut(withoutBuild, "-")
	out := parsedVersion{}
	for _, n := range strings.Split(core, ".") {
		// parseInt(n, 10) || 0: NaN and -0 both become 0.
		f := clientkit.JSParseInt(n, 10)
		if f != f || f == 0 {
			f = 0
		}
		out.core = append(out.core, f)
	}
	if hasDash && pre != "" {
		out.prerelease = strings.Split(pre, ".")
	}
	return out
}

// allDigits is /^\d+$/: ASCII digits only.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareIdentifiers(a, b string) float64 {
	an, bn := allDigits(a), allDigits(b)
	if an && bn {
		return clientkit.JSNumber(a) - clientkit.JSNumber(b)
	}
	if an != bn {
		if an {
			return -1
		}
		return 1
	}
	// JS < on strings compares UTF-16 code units.
	return float64(slices.Compare(clientkit.JSUnits(a), clientkit.JSUnits(b)))
}

// CompareVersions orders by semver precedence: a prerelease ("0.8.0-rc.1")
// sorts below its final release, and numeric prerelease parts compare as
// numbers (rc.10 > rc.9). Only the sign is meaningful, but the value is the
// TS's own difference.
func CompareVersions(a, b string) float64 {
	av, bv := parseVersion(a), parseVersion(b)
	for i := range max(len(av.core), len(bv.core)) {
		var x, y float64
		if i < len(av.core) {
			x = av.core[i]
		}
		if i < len(bv.core) {
			y = bv.core[i]
		}
		if x != y {
			return x - y
		}
	}
	if len(av.prerelease) == 0 || len(bv.prerelease) == 0 {
		return float64(len(bv.prerelease) - len(av.prerelease))
	}
	for i := range min(len(av.prerelease), len(bv.prerelease)) {
		// NaN !== 0 too, so a NaN comparison is returned.
		if c := compareIdentifiers(av.prerelease[i], bv.prerelease[i]); c != 0 {
			return c
		}
	}
	return float64(len(av.prerelease) - len(bv.prerelease))
}

// IsPrerelease reports whether version has a prerelease part.
func IsPrerelease(version string) bool {
	return len(parseVersion(version).prerelease) > 0
}

// ShouldOfferUpdate: release candidates are for beta testers, who install
// them by hand, so a stable install is never offered one. A candidate
// install is offered anything newer, including its own final.
// flaggedPrerelease is the hub's `prerelease === true`.
func ShouldOfferUpdate(latestVersion string, flaggedPrerelease bool, current string) bool {
	if (flaggedPrerelease || IsPrerelease(latestVersion)) && !IsPrerelease(current) {
		return false
	}
	return CompareVersions(latestVersion, current) > 0
}

// LatestReleaseRoute: the hub answers with the latest stable release unless
// asked for candidates, and a candidate install is offered newer
// candidates, so it asks.
func LatestReleaseRoute(baseRoute, current string) string {
	if IsPrerelease(current) {
		return baseRoute + "?channel=prerelease"
	}
	return baseRoute
}
