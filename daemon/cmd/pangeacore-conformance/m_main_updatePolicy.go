package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"

// src/main/updatePolicy.ts -> daemon/desktopcore/app/updatepolicy.go
func init() {
	registerPure("main/updatePolicy.compareVersions", func(a []any) (any, error) {
		return app.CompareVersions(str(a, 0), str(a, 1)), nil
	})
	registerPure("main/updatePolicy.isPrerelease", func(a []any) (any, error) {
		return app.IsPrerelease(str(a, 0)), nil
	})
	registerPure("main/updatePolicy.shouldOfferUpdate", func(a []any) (any, error) {
		latest, _ := arg(a, 0).(map[string]any)
		version, _ := latest["version"].(string)
		// latest.prerelease === true: only the boolean counts.
		flagged := latest["prerelease"] == true
		return app.ShouldOfferUpdate(version, flagged, str(a, 1)), nil
	})
	registerPure("main/updatePolicy.latestReleaseRoute", func(a []any) (any, error) {
		return app.LatestReleaseRoute(str(a, 0), str(a, 1)), nil
	})
}
