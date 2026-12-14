package linuxos

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// VulkanSkipVar is the Vulkan loader's list of drivers not to load, as
// globs on their manifests' names (loader 1.3.234 and later; an older one
// ignores it).
const VulkanSkipVar = "VK_LOADER_DRIVERS_DISABLE"

// vulkanChoiceVars choose a process's Vulkan drivers or GPU. When one is
// set, the user or a launcher chose, and the app leaves the choice alone.
var vulkanChoiceVars = []string{
	"VK_LOADER_DRIVERS_DISABLE", "VK_LOADER_DRIVERS_SELECT",
	"VK_DRIVER_FILES", "VK_ICD_FILENAMES", "VK_ADD_DRIVER_FILES",
	"__NV_PRIME_RENDER_OFFLOAD", "DRI_PRIME", "MESA_VK_DEVICE_SELECT",
	"GSK_RENDERER", "GDK_VULKAN_DEVICE",
}

// GPU is a DRM device: its PCI vendor ("0x10de") and whether the firmware
// lit the screen with it (boot_vga), the GPU a desktop runs on.
type GPU struct {
	Vendor string
	Boot   bool
}

const (
	vendorNVIDIA = "0x10de"
	vendorIntel  = "0x8086"
	vendorAMD    = "0x1002"
)

// VulkanDriversToSkip is the VulkanSkipVar that keeps NVIDIA's Vulkan
// driver out of the app, or "" to let the loader load every driver. It is
// for a laptop whose screen runs on the other GPU, Intel's or AMD's, with
// that GPU's own Vulkan driver installed: GTK draws on the GPU the desktop
// runs on (Mesa's device-select layer lists it first), but the loader
// loads every driver to list the GPUs, and NVIDIA's added about 100 MB to
// an app that never drew a frame with it.
func VulkanDriversToSkip(getenv func(string) string, gpus []GPU, drivers []string) string {
	for _, k := range vulkanChoiceVars {
		if getenv(k) != "" {
			return ""
		}
	}
	boot := slices.IndexFunc(gpus, func(g GPU) bool { return g.Boot })
	nvidia := slices.ContainsFunc(gpus, func(g GPU) bool { return g.Vendor == vendorNVIDIA })
	if boot < 0 || !nvidia {
		return ""
	}
	var own []string // the boot GPU's drivers' manifest names
	switch gpus[boot].Vendor {
	case vendorIntel:
		own = []string{"intel"}
	case vendorAMD:
		own = []string{"radeon", "amd"}
	default:
		return ""
	}
	for _, d := range drivers {
		name := strings.ToLower(filepath.Base(d))
		if strings.Contains(name, "nvidia") {
			continue
		}
		for _, o := range own {
			if strings.Contains(name, o) {
				return "*nvidia*"
			}
		}
	}
	return ""
}

// GPUs lists the DRM devices in sys (/sys/class/drm): its cardN entries,
// not their connectors.
func GPUs(sys string) []GPU {
	entries, _ := os.ReadDir(sys)
	var out []GPU
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "card") || strings.Contains(name, "-") {
			continue
		}
		dev := filepath.Join(sys, name, "device")
		vendor, err := os.ReadFile(filepath.Join(dev, "vendor"))
		if err != nil {
			continue
		}
		boot, _ := os.ReadFile(filepath.Join(dev, "boot_vga"))
		out = append(out, GPU{Vendor: strings.TrimSpace(string(vendor)), Boot: strings.TrimSpace(string(boot)) == "1"})
	}
	return out
}

// VulkanDrivers lists the Vulkan driver manifests where the loader finds
// them: vulkan/icd.d under XDG_CONFIG_DIRS, /etc, XDG_DATA_HOME,
// XDG_DATA_DIRS and the usual data directories.
func VulkanDrivers(getenv func(string) string) []string {
	list := func(v, def string) []string {
		if v == "" {
			v = def
		}
		return strings.Split(v, ":")
	}
	dirs := list(getenv("XDG_CONFIG_DIRS"), "/etc/xdg")
	dirs = append(dirs, "/etc")
	if home := getenv("XDG_DATA_HOME"); home != "" {
		dirs = append(dirs, home)
	} else if h := getenv("HOME"); h != "" {
		dirs = append(dirs, filepath.Join(h, ".local", "share"))
	}
	dirs = append(dirs, list(getenv("XDG_DATA_DIRS"), "/usr/local/share:/usr/share")...)
	dirs = append(dirs, "/usr/local/share", "/usr/share")
	var out []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		m, _ := filepath.Glob(filepath.Join(d, "vulkan", "icd.d", "*.json"))
		out = append(out, m...)
	}
	return out
}

// vulkanSkip is the VulkanSkipVar the app set for itself, while it is set.
var vulkanSkip struct {
	sync.Mutex
	value string
}

// SkipVulkanDrivers sets VulkanSkipVar for the GTK renderer to come.
func SkipVulkanDrivers(v string) {
	vulkanSkip.Lock()
	defer vulkanSkip.Unlock()
	if os.Setenv(VulkanSkipVar, v) == nil {
		vulkanSkip.value = v
	}
}

// EndVulkanSkip takes the app's VulkanSkipVar back out once the renderer
// has loaded its drivers, so that the programs the app starts load all of
// theirs.
func EndVulkanSkip() {
	vulkanSkip.Lock()
	defer vulkanSkip.Unlock()
	if vulkanSkip.value != "" && os.Getenv(VulkanSkipVar) == vulkanSkip.value {
		_ = os.Unsetenv(VulkanSkipVar)
	}
	vulkanSkip.value = ""
}

// ChildEnv is the environment for a program the app starts (exec.Cmd's
// Env): its own, without the VulkanSkipVar it set for itself, or nil for
// its own as it is.
func ChildEnv() []string {
	vulkanSkip.Lock()
	defer vulkanSkip.Unlock()
	if vulkanSkip.value == "" {
		return nil
	}
	own := VulkanSkipVar + "=" + vulkanSkip.value
	return slices.DeleteFunc(os.Environ(), func(kv string) bool { return kv == own })
}
