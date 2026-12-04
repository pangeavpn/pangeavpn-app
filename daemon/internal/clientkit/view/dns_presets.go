package view

// Port of src/renderer/dnsPresets.ts.

import "slices"

// DNSPreset is a provider's IPv4 resolver pair.
type DNSPreset struct {
	Name    string
	Servers []string
}

// DNSPresets lists the providers in the order the settings offer them.
var DNSPresets = []DNSPreset{
	{Name: "adguard", Servers: []string{"94.140.14.14", "94.140.15.15"}},
	{Name: "cloudflare", Servers: []string{"1.1.1.1", "1.0.0.1"}},
	{Name: "quad9", Servers: []string{"9.9.9.9", "149.112.112.112"}},
	{Name: "cloudflareFamily", Servers: []string{"1.1.1.3", "1.0.0.3"}},
	{Name: "google", Servers: []string{"8.8.8.8", "8.8.4.4"}},
}

// DNS choices besides the preset names.
const (
	DNSChoiceAutomatic = "automatic"
	DNSChoiceCustom    = "custom"
)

// DNSChoiceFor names the choice a stored resolver list corresponds to.
func DNSChoiceFor(servers []string) string {
	if len(servers) == 0 {
		return DNSChoiceAutomatic
	}
	for _, preset := range DNSPresets {
		if slices.Equal(servers, preset.Servers) {
			return preset.Name
		}
	}
	return DNSChoiceCustom
}

// DNSServersFor is the resolver list a choice stores. Custom has no fixed
// addresses (ok false; TS null); automatic deliberately resolves to an empty
// override. The list is the caller's own copy. A choice that is none of
// these panics, as the TypeScript throws a TypeError for it.
func DNSServersFor(choice string) (servers []string, ok bool) {
	if choice == DNSChoiceAutomatic {
		return []string{}, true
	}
	if choice == DNSChoiceCustom {
		return nil, false
	}
	for _, preset := range DNSPresets {
		if preset.Name == choice {
			return slices.Clone(preset.Servers), true
		}
	}
	panic("view: unknown DNS choice " + choice)
}
