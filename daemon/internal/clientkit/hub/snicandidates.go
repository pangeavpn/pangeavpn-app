package hub

// Port of src/shared/sniCandidates.ts.

import "slices"

// sniProbeCandidates are in the ladder's order: OS updates and pinned Apple
// services must survive inspection or break, so they are the likeliest to
// pass untouched.
var sniProbeCandidates = []string{
	"swdist.apple.com",
	"swscan.apple.com",
	"gdmf.apple.com",
	"oscdn.apple.com",
	"updates.cdn-apple.com",
	"courier.push.apple.com",
	"update.googleapis.com",
	"dl.google.com",
	"download.windowsupdate.com",
	"objects.githubusercontent.com",
	"www.microsoft.com",
}

// SNIProbeCandidates returns a copy of the probe ladder (TS: SNI_PROBE_CANDIDATES).
func SNIProbeCandidates() []string {
	return slices.Clone(sniProbeCandidates)
}
