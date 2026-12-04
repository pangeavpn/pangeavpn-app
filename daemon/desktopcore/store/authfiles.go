package store

// A port of apps/desktop/src/main/authFiles.ts.
//
// Every credential-bearing file auth.ts keeps in the user state directory.
// Sign-out deletes them one by one; the panic wipe removes the whole
// directory, and its tests pin that each of these sits inside it.
const (
	AuthSessionFile     = "auth-session.dat"
	AuthLicenseKeyFile  = "license-key.dat"
	AuthIdentityKeyFile = "identity-key.dat"
	AuthLegacyWgKeyFile = "wg-device-key.dat"
	// AuthNamesWrapFile is the device-names wrap key a browser sign-in was
	// handed (app tokens only).
	AuthNamesWrapFile = "names-wrap.dat"
)

// AuthFileName is one AUTH_FILE_NAMES entry: its TS key and the file name.
type AuthFileName struct {
	Key  string
	Name string
}

// AuthFileNames is AUTH_FILE_NAMES, in its declaration order.
var AuthFileNames = []AuthFileName{
	{"session", AuthSessionFile},
	{"licenseKey", AuthLicenseKeyFile},
	{"identityKey", AuthIdentityKeyFile},
	{"legacyWgKey", AuthLegacyWgKeyFile},
	{"namesWrap", AuthNamesWrapFile},
}
