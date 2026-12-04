package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"

// src/main/macUpdatePackage.ts -> daemon/desktopcore/app/macupdatepackage.go
func init() {
	registerPure("main/macUpdatePackage.macPackageAsset", func(a []any) (any, error) {
		if asset := app.MacPackageAssetFor(str(a, 0), str(a, 1)); asset != nil {
			return asset, nil
		}
		return nil, nil
	})
	registerPure("main/macUpdatePackage.expectedDigest", func(a []any) (any, error) {
		if digest, ok := app.ExpectedDigest(str(a, 0), str(a, 1)); ok {
			return digest, nil
		}
		return nil, nil
	})
}
