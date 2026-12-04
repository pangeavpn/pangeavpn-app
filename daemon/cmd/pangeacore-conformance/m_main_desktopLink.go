package main

import (
	"crypto/ecdh"
	"encoding/base64"
	"errors"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
)

// src/main/desktopLink.ts -> daemon/desktopcore/app/desktoplink.go
//
// Bytes cross as standard base64. A keypair crosses as its raw private and
// public keys; the adapter rebuilds the KeyObject the TS API exposes.
func init() {
	registerPure("main/desktopLink.constants", func([]any) (any, error) {
		return map[string]string{
			"DESKTOP_LINK_ORIGIN":       app.DesktopLinkOrigin,
			"DESKTOP_LINK_PATH":         app.DesktopLinkPath,
			"DESKTOP_LINK_REDEEM_ROUTE": app.DesktopLinkRedeemRoute,
		}, nil
	})
	registerPure("main/desktopLink.generateDesktopLinkKeys", func([]any) (any, error) {
		keys, err := app.GenerateDesktopLinkKeys()
		if err != nil {
			return nil, err
		}
		return keysWire(keys), nil
	})
	registerPure("main/desktopLink.desktopLinkKeysFromRaw", func(a []any) (any, error) {
		raw, err := base64.StdEncoding.DecodeString(str(a, 0))
		if err != nil {
			return nil, err
		}
		keys, err := app.DesktopLinkKeysFromRaw(raw)
		if err != nil {
			return nil, err
		}
		return keysWire(keys), nil
	})
	registerPure("main/desktopLink.newDesktopLinkState", func([]any) (any, error) {
		return app.NewDesktopLinkState(), nil
	})
	registerPure("main/desktopLink.buildDesktopLinkUrl", func(a []any) (any, error) {
		return app.BuildDesktopLinkURL(str(a, 0), str(a, 1), str(a, 2)), nil
	})
	registerPure("main/desktopLink.desktopLinkPairingCode", func(a []any) (any, error) {
		pub, err := base64.StdEncoding.DecodeString(str(a, 0))
		if err != nil {
			return nil, err
		}
		return app.DesktopLinkPairingCode(pub), nil
	})
	registerPure("main/desktopLink.normalizeDesktopLinkCode", func(a []any) (any, error) {
		// typeof input !== "string" is null.
		input, ok := arg(a, 0).(string)
		if !ok {
			return nil, nil
		}
		if code, ok := app.NormalizeDesktopLinkCode(input); ok {
			return code, nil
		}
		return nil, nil
	})
	registerPure("main/desktopLink.formatDesktopLinkCodeInput", func(a []any) (any, error) {
		return app.FormatDesktopLinkCodeInput(str(a, 0)), nil
	})
	registerPure("main/desktopLink.openDesktopLinkSeal", func(a []any) (any, error) {
		keys, err := keysFromWire(a, 1)
		if err != nil {
			return nil, err
		}
		credential, err := app.OpenDesktopLinkSeal(arg(a, 0), keys)
		return credential, desktopLinkError(err)
	})
	registerPure("main/desktopLink.openDesktopLinkNamesWrap", func(a []any) (any, error) {
		keys, err := keysFromWire(a, 1)
		if err != nil {
			return nil, err
		}
		key, err := app.OpenDesktopLinkNamesWrap(arg(a, 0), keys)
		if err != nil {
			return nil, desktopLinkError(err)
		}
		return base64.StdEncoding.EncodeToString(key), nil
	})
}

func keysWire(keys app.DesktopLinkKeys) map[string]string {
	return map[string]string{
		"privateKey": base64.StdEncoding.EncodeToString(keys.Private.Bytes()),
		"publicKey":  base64.StdEncoding.EncodeToString(keys.PublicKey),
		"k":          keys.K,
	}
}

// keysFromWire takes {privateKey, publicKey} as raw base64: the TS uses
// the keys object's own publicKey in the HKDF salt, so it is not re-derived.
func keysFromWire(a []any, i int) (app.DesktopLinkKeys, error) {
	var w struct {
		PrivateKey string `json:"privateKey"`
		PublicKey  string `json:"publicKey"`
	}
	if err := decodeInto(a, i, &w); err != nil {
		return app.DesktopLinkKeys{}, err
	}
	raw, err := base64.StdEncoding.DecodeString(w.PrivateKey)
	if err != nil {
		return app.DesktopLinkKeys{}, err
	}
	pub, err := base64.StdEncoding.DecodeString(w.PublicKey)
	if err != nil {
		return app.DesktopLinkKeys{}, err
	}
	private, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return app.DesktopLinkKeys{}, err
	}
	return app.DesktopLinkKeys{Private: private, PublicKey: pub}, nil
}

// desktopLinkError names the error class the adapter rebuilds.
func desktopLinkError(err error) error {
	var seal *app.DesktopLinkSealError
	if errors.As(err, &seal) {
		return &ErrorReply{Kind: "DesktopLinkSealError", Message: seal.Message}
	}
	return err
}
