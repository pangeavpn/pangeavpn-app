package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
)

// src/main/secureStore.ts -> daemon/desktopcore/store/securestore.go
//
// One store per adapter process, as the TS module's write queues are per
// process. It has no LegacyKeychain: under `node --test` the TS module's
// import("electron") fails, so safeStorage files are never decrypted there
// either. The platform keychains have their own Go tests.
func init() {
	registerOp("main/secureStore", func(_ context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Method   string `json:"method"`
			FilePath string `json:"filePath"`
			Value    string `json:"value"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		st := s.Object("secureStore", func() any { return store.NewSecureStore(nil) }).(*store.SecureStore)
		switch a.Method {
		case "writeSecret":
			return nil, storeErrorReply(st.WriteSecret(a.FilePath, a.Value))
		case "readSecret":
			if value, ok := st.ReadSecret(a.FilePath); ok {
				return value, nil
			}
			return nil, nil
		}
		return nil, fmt.Errorf("secureStore.%s is not ported", a.Method)
	})
}
