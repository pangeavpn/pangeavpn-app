package deaddrop

import (
	"encoding/base64"
	"testing"
)

// The keys must stay byte-for-byte those deadDropKeys.ts pins: a client
// with any other key rejects every published bootstrap file.
func TestDeadDropKeysAreThePinnedOnes(t *testing.T) {
	if DeadDropKeys.Active != "d1fIudP+7WehrFOqar8LxneSKuvBSQlIHsqKgQXTJFQ=" ||
		DeadDropKeys.Reserve != "btSYGcZsOJ+G1UkSYiowPrFnbRA3yt12QwMI7XEmpS0=" {
		t.Fatalf("DeadDropKeys changed: %+v", DeadDropKeys)
	}
	for _, k := range []string{DeadDropKeys.Active, DeadDropKeys.Reserve} {
		raw, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(raw) != 32 {
			t.Fatalf("key %q is not 32 raw bytes: %v", k, err)
		}
	}
}
