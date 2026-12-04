package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
)

// src/main/runtimeFiles.ts -> daemon/desktopcore/store/runtimefiles.go
func init() {
	registerPure("main/runtimeFiles.TOKEN_SHAPE_PATTERN", func([]any) (any, error) {
		return store.TokenShapePattern.String(), nil
	})
	registerPure("main/runtimeFiles.tokenPermissionMessage", func([]any) (any, error) {
		return store.TokenPermissionMessage(), nil
	})
	registerOp("main/runtimeFiles", func(_ context.Context, _ *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Method  string `json:"method"`
			AppDir  string `json:"appDir"`
			Options struct {
				DaemonOwnsDir bool `json:"daemonOwnsDir"`
			} `json:"options"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		if a.Method != "ensureRuntimeFiles" {
			return nil, fmt.Errorf("runtimeFiles.%s is not ported", a.Method)
		}
		return nil, storeErrorReply(store.EnsureRuntimeFiles(a.AppDir, store.RuntimeFileOptions{DaemonOwnsDir: a.Options.DaemonOwnsDir}))
	})
}
