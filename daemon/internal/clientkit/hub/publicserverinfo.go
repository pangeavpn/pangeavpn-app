package hub

// Port of src/shared/publicServerInfo.ts.

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// ToPublicServerInfo strips per-node transport credentials before a server
// list crosses into the renderer. server is the hub's entry as decoded JSON
// (a *clientkit.OrderedJSObject or a map).
func ToPublicServerInfo(server any) *clientkit.OrderedJSObject {
	out := clientkit.NewOrderedJSObject()
	set := func(key string, value any) {
		// A property that is undefined is one JSON.stringify leaves out.
		if value != clientkit.Undefined {
			out.Set(key, value)
		}
	}
	set("id", prop(server, "id"))
	set("name", prop(server, "name"))
	set("region", prop(server, "region"))
	set("country", prop(server, "country"))
	set("load", prop(server, "load"))
	set("multihop", prop(server, "multihop") == true)
	set("naive", clientkit.JSTruthy(prop(server, "naive")))
	set("reality", clientkit.JSTruthy(prop(server, "reality")))
	set("hysteria2", clientkit.JSTruthy(prop(server, "hysteria2")))
	set("shadowsocks", clientkit.JSTruthy(prop(server, "shadowsocks")))
	set("anytls", clientkit.JSTruthy(prop(server, "anytls")))
	set("tuic", clientkit.JSTruthy(prop(server, "tuic")))
	// Only a block the profile would carry, so the picker never offers a dead wss.
	_, wss := profile.BuildWSSProfile(prop(server, "wss"))
	set("wss", wss)
	set("cdn", clientkit.JSTruthy(prop(server, "cdn")))
	// Boolean(server.cdn?.vmess?.uuid)
	cdnws := false
	if cdn := prop(server, "cdn"); cdn != nil && cdn != clientkit.Undefined {
		if vmess := prop(cdn, "vmess"); vmess != nil && vmess != clientkit.Undefined {
			cdnws = clientkit.JSTruthy(prop(vmess, "uuid"))
		}
	}
	set("cdnws", cdnws)
	set("snowflake", clientkit.JSTruthy(prop(server, "snowflake")))
	return out
}

// prop is `v.key` on a decoded JSON value: undefined when v has no such
// property (or is not an object at all).
func prop(v any, key string) any {
	switch o := v.(type) {
	case map[string]any:
		if value, ok := o[key]; ok {
			return value
		}
	case *clientkit.OrderedJSObject:
		if o != nil {
			if value, ok := o.Get(key); ok {
				return value
			}
		}
	case clientkit.JSObject:
		for _, p := range o {
			if p.Key == key {
				return p.Value
			}
		}
	}
	return clientkit.Undefined
}
