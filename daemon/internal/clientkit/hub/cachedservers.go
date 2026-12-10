package hub

// Port of src/shared/cachedServers.ts.
//
// Validation for the node list cached to settings.json. Only the fields
// provision() needs are checked; the daemon rejects a malformed transport
// block itself. Servers stay the decoded JSON objects they were stored as, so
// every transport block (and any field this code does not know) passes
// through untouched, as it did in the TS.

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func isNonEmptyString(value any) bool {
	s, ok := value.(string)
	return ok && clientkit.JSTrim(s) != ""
}

func isOptionalBlock(value any) bool {
	if value == nil || value == clientkit.Undefined {
		return true
	}
	_, isObject := value.(map[string]any)
	return isObject
}

// IsCachedServer reports whether value is a server provision() can use (TS:
// a type guard for ServerInfo).
func IsCachedServer(value any) bool {
	s, ok := value.(map[string]any)
	if !ok || s == nil {
		return false
	}
	if !isNonEmptyString(s["id"]) || !isNonEmptyString(s["name"]) {
		return false
	}
	if !isNonEmptyString(s["region"]) || !isNonEmptyString(s["country"]) {
		return false
	}

	cloak, ok := s["cloak"].(map[string]any)
	if !ok || cloak == nil {
		return false
	}
	if !isNonEmptyString(cloak["remoteHost"]) {
		return false
	}
	if !isNonEmptyString(cloak["uid"]) || !isNonEmptyString(cloak["publicKey"]) {
		return false
	}
	if port, present := cloak["remotePort"]; present && port != clientkit.Undefined {
		n, isNumber := jsNumber(port)
		if !(isNumber && clientkit.IsJSInteger(n) && n > 0 && n <= 65535) {
			return false
		}
	}

	return isOptionalBlock(field(s, "naive")) &&
		isOptionalBlock(field(s, "reality")) &&
		isOptionalBlock(field(s, "hysteria2")) &&
		isOptionalBlock(field(s, "shadowsocks")) &&
		isOptionalBlock(field(s, "anytls")) &&
		isOptionalBlock(field(s, "tuic")) &&
		isOptionalBlock(field(s, "wss")) &&
		isOptionalBlock(field(s, "cdn")) &&
		isOptionalBlock(field(s, "snowflake"))
}

// RestoreCachedServers validates and deduplicates by id, order preserved. The
// first entry for an id wins. The servers returned are the stored objects
// themselves, not copies, as in the TS.
func RestoreCachedServers(stored any) []map[string]any {
	list, ok := stored.([]any)
	if !ok {
		return []map[string]any{}
	}
	out := []map[string]any{}
	for _, candidate := range list {
		if !IsCachedServer(candidate) {
			continue
		}
		server := candidate.(map[string]any)
		duplicate := false
		for _, s := range out {
			if s["id"] == server["id"] {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		out = append(out, server)
	}
	return out
}

// field is `obj.key`: the value, or clientkit.Undefined when it is absent.
func field(obj map[string]any, key string) any {
	if v, ok := obj[key]; ok {
		return v
	}
	return clientkit.Undefined
}
