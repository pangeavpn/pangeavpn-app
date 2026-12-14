package linuxos

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestVulkanDriversToSkip(t *testing.T) {
	intel := GPU{Vendor: "0x8086", Boot: true}
	amd := GPU{Vendor: "0x1002", Boot: true}
	nvidia := GPU{Vendor: "0x10de"}
	icd := func(names ...string) []string {
		var out []string
		for _, n := range names {
			out = append(out, "/usr/share/vulkan/icd.d/"+n)
		}
		return out
	}
	for _, c := range []struct {
		name    string
		env     map[string]string
		gpus    []GPU
		drivers []string
		want    string
	}{
		{"an Intel laptop with an NVIDIA GPU", nil, []GPU{nvidia, intel}, icd("intel_icd.json", "intel_hasvk_icd.json", "nvidia_icd.json"), "*nvidia*"},
		{"an AMD laptop with an NVIDIA GPU", nil, []GPU{amd, nvidia}, icd("radeon_icd.x86_64.json", "nvidia_icd.json"), "*nvidia*"},
		{"PRIME offload asked for", map[string]string{"__NV_PRIME_RENDER_OFFLOAD": "1"}, []GPU{nvidia, intel}, icd("intel_icd.json", "nvidia_icd.json"), ""},
		{"DRI_PRIME set", map[string]string{"DRI_PRIME": "1"}, []GPU{nvidia, intel}, icd("intel_icd.json", "nvidia_icd.json"), ""},
		{"drivers chosen already", map[string]string{"VK_LOADER_DRIVERS_SELECT": "*intel*"}, []GPU{nvidia, intel}, icd("intel_icd.json", "nvidia_icd.json"), ""},
		{"a renderer chosen", map[string]string{"GSK_RENDERER": "ngl"}, []GPU{nvidia, intel}, icd("intel_icd.json", "nvidia_icd.json"), ""},
		{"the screen on the NVIDIA GPU", nil, []GPU{{Vendor: "0x10de", Boot: true}, {Vendor: "0x8086"}}, icd("intel_icd.json", "nvidia_icd.json"), ""},
		{"no NVIDIA GPU", nil, []GPU{intel}, icd("intel_icd.json", "nvidia_icd.json"), ""},
		{"only an NVIDIA GPU", nil, []GPU{{Vendor: "0x10de", Boot: true}}, icd("nvidia_icd.json"), ""},
		{"no Intel Vulkan driver, only a software one", nil, []GPU{nvidia, intel}, icd("lvp_icd.x86_64.json", "nvidia_icd.json"), ""},
		{"no boot GPU known", nil, []GPU{nvidia, {Vendor: "0x8086"}}, icd("intel_icd.json", "nvidia_icd.json"), ""},
	} {
		got := VulkanDriversToSkip(func(k string) string { return c.env[k] }, c.gpus, c.drivers)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGPUsReadsSysfs(t *testing.T) {
	sys := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(sys, "card0", "device", "vendor"), "0x10de\n")
	write(filepath.Join(sys, "card0", "device", "boot_vga"), "0\n")
	write(filepath.Join(sys, "card1", "device", "vendor"), "0x8086\n")
	write(filepath.Join(sys, "card1", "device", "boot_vga"), "1\n")
	write(filepath.Join(sys, "card0-HDMI-A-3", "status"), "connected\n")
	write(filepath.Join(sys, "renderD128", "device", "vendor"), "0x8086\n")
	got := GPUs(sys)
	want := []GPU{{Vendor: "0x10de"}, {Vendor: "0x8086", Boot: true}}
	if !slices.Equal(got, want) {
		t.Fatalf("GPUs: %v, want %v", got, want)
	}
}

func TestVulkanDriversFindsManifests(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "share")
	if err := os.MkdirAll(filepath.Join(data, "vulkan", "icd.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(data, "vulkan", "icd.d", "intel_icd.x86_64.json")
	if err := os.WriteFile(manifest, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"XDG_DATA_DIRS": data, "XDG_CONFIG_DIRS": filepath.Join(root, "etc"), "HOME": root}
	if got := VulkanDrivers(func(k string) string { return env[k] }); !slices.Contains(got, manifest) {
		t.Fatalf("VulkanDrivers: %v, no %s", got, manifest)
	}
}

// The app's own skip reaches its renderer, not the programs it starts,
// and goes once the renderer has its drivers. One the user set is theirs.
func TestVulkanSkipStaysWithTheApp(t *testing.T) {
	t.Setenv(VulkanSkipVar, "")
	os.Unsetenv(VulkanSkipVar)
	SkipVulkanDrivers("*nvidia*")
	if got := os.Getenv(VulkanSkipVar); got != "*nvidia*" {
		t.Fatalf("the app's environment has %q", got)
	}
	env := ChildEnv()
	if env == nil || slices.Contains(env, VulkanSkipVar+"=*nvidia*") {
		t.Fatalf("a child's environment keeps the skip: %v", env != nil)
	}
	EndVulkanSkip()
	if _, set := os.LookupEnv(VulkanSkipVar); set {
		t.Fatal("still set once the renderer has its drivers")
	}
	if ChildEnv() != nil {
		t.Fatal("a child's environment is rewritten with nothing to drop")
	}
	t.Setenv(VulkanSkipVar, "*intel*")
	EndVulkanSkip()
	if os.Getenv(VulkanSkipVar) != "*intel*" || ChildEnv() != nil {
		t.Fatal("the user's own setting was touched")
	}
}
