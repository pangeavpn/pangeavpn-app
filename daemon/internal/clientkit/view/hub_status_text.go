package view

// Port of src/renderer/hubStatusText.ts.

// Param is one interpolation parameter of a message: a string or a number.
// A message's parameters keep the order the TypeScript object literal gave
// them, so a front end that echoes them (as the tests do) sees the same text.
type Param struct {
	Name  string
	Value any
}

// Translate is the renderer's `t`: it looks up key in the front end's
// catalogue and interpolates params. params is nil where the TypeScript
// called t(key) with no parameters at all.
type Translate func(key string, params []Param) string

// HubMethodNames lists the hub transport methods in their settings order.
var HubMethodNames = []string{"directIp", "reality", "shadowsocks", "fronted", "normal"}

// HubMethodTitleKeys names each hub method's settings title.
var HubMethodTitleKeys = map[string]string{
	"directIp":    "settings.provisioning.directIp.title",
	"reality":     "settings.provisioning.hubReality.title",
	"shadowsocks": "settings.provisioning.hubShadowsocks.title",
	"fronted":     "settings.provisioning.hubFronted.title",
	"normal":      "settings.provisioning.hubNormal.title",
}

var hubUnavailableKeys = map[string]string{
	"noAddress":     "settings.provisioning.result.noAddress",
	"noCredentials": "settings.provisioning.result.noCredentials",
	"noRelay":       "settings.provisioning.result.noRelay",
	"busy":          "settings.provisioning.result.busy",
}

// HubStatus mirrors HubStatus in src/shared/hubMethods.ts. Active is the
// method carrying hub traffic right now and Detail the address it won on;
// "" stands for the TypeScript's null.
type HubStatus struct {
	Methods map[string]bool `json:"methods"`
	Active  string          `json:"active"`
	Detail  string          `json:"detail"`
}

// HubMethodTestResult mirrors HubMethodTestResult in
// src/shared/hubMethods.ts; "" stands for an absent Detail or Unavailable.
type HubMethodTestResult struct {
	Method      string  `json:"method"`
	OK          bool    `json:"ok"`
	Detail      string  `json:"detail"`
	Unavailable string  `json:"unavailable"`
	Ms          float64 `json:"ms"`
}

// HubActiveText names the method carrying hub traffic, with the address it
// won on when the main process reported one.
func HubActiveText(status HubStatus, t Translate) string {
	if status.Active == "" {
		return t("settings.provisioning.active.none", nil)
	}
	method := t(HubMethodTitleKeys[status.Active], nil)
	if status.Detail != "" {
		return t("settings.provisioning.active.detail", []Param{{"method", method}, {"detail", status.Detail}})
	}
	return t("settings.provisioning.active.using", []Param{{"method", method}})
}

// HubTestText: a method that had nothing to try reports why, rather than
// reading as a failure of the network.
func HubTestText(result HubMethodTestResult, t Translate) string {
	if result.Unavailable != "" {
		key := hubUnavailableKeys[result.Unavailable]
		if result.Unavailable == "noCredentials" && result.Method == "reality" {
			key = "settings.provisioning.result.noRealityCredentials"
		}
		return t(key, nil)
	}
	if !result.OK {
		return t("settings.provisioning.result.fail", nil)
	}
	if result.Detail != "" {
		return t("settings.provisioning.result.okDetail", []Param{{"detail", result.Detail}, {"ms", result.Ms}})
	}
	return t("settings.provisioning.result.ok", []Param{{"ms", result.Ms}})
}
