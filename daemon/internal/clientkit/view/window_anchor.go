package view

// Port of src/main/windowAnchor.ts.
//
// Parks the frameless popover next to the tray icon: pick the icon's display,
// read the panel edge off the work-area insets, hug that edge. Coordinates
// are the platform's screen coordinates, as Electron reported them.

import (
	"math"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// AnchorRect is a screen rectangle.
type AnchorRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// AnchorDisplay is one monitor: its full bounds and the work area its
// panels, docks and taskbars leave free.
type AnchorDisplay struct {
	Bounds   AnchorRect `json:"bounds"`
	WorkArea AnchorRect `json:"workArea"`
}

// AnchorPoint is a screen position.
type AnchorPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// AnchorSize is the popover's size.
type AnchorSize struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// AnchorInput is everything the placement depends on. Cursor and TrayBounds
// are nil when unknown; Platform is Node's name for the OS ("darwin",
// "win32", "linux").
type AnchorInput struct {
	Displays   []AnchorDisplay `json:"displays"`
	Primary    AnchorDisplay   `json:"primary"`
	Cursor     *AnchorPoint    `json:"cursor"`
	TrayBounds *AnchorRect     `json:"trayBounds"`
	Size       AnchorSize      `json:"size"`
	Platform   string          `json:"platform"`
}

// The screen edge a panel (taskbar, dock, menu bar) sits on.
const (
	PanelEdgeTop    = "top"
	PanelEdgeBottom = "bottom"
	PanelEdgeLeft   = "left"
	PanelEdgeRight  = "right"
)

// HasTrayBounds: real tray bounds come from macOS/Windows; AppIndicator
// trays hand back zeros.
func HasTrayBounds(rect *AnchorRect) bool {
	return rect != nil && rect.Width > 0 && rect.Height > 0
}

func containsPoint(rect AnchorRect, point AnchorPoint) bool {
	return point.X >= rect.X &&
		point.X < rect.X+rect.Width &&
		point.Y >= rect.Y &&
		point.Y < rect.Y+rect.Height
}

func centerOf(rect AnchorRect) AnchorPoint {
	return AnchorPoint{X: rect.X + rect.Width/2, Y: rect.Y + rect.Height/2}
}

// clamp is Math.max(min, Math.min(value, max)); Go's math.Max and math.Min
// treat NaN and signed zeros as JavaScript's do.
func clamp(value, lo, hi float64) float64 {
	return math.Max(lo, math.Min(value, hi))
}

// PickDisplay picks the display holding the tray icon, else the pointer,
// else the primary one. The icon beats the pointer: menu and keyboard paths
// have no pointer to go on. It returns a pointer into input.Displays, or to
// input.Primary.
func PickDisplay(input *AnchorInput) *AnchorDisplay {
	displays := make([]*AnchorDisplay, len(input.Displays))
	for i := range input.Displays {
		displays[i] = &input.Displays[i]
	}
	if len(displays) == 0 {
		displays = []*AnchorDisplay{&input.Primary}
	}
	var trayPoint *AnchorPoint
	if HasTrayBounds(input.TrayBounds) {
		center := centerOf(*input.TrayBounds)
		trayPoint = &center
	}

	for _, point := range []*AnchorPoint{trayPoint, input.Cursor} {
		if point == nil {
			continue
		}
		for _, display := range displays {
			if containsPoint(display.Bounds, *point) {
				return display
			}
		}
	}
	return &input.Primary
}

// PanelEdge reads the panel's edge off the display's work-area insets.
func PanelEdge(display AnchorDisplay, platform string) string {
	// Insets on macOS follow the Dock, not the menu bar the status item lives in.
	if platform == "darwin" {
		return PanelEdgeTop
	}

	bounds, workArea := display.Bounds, display.WorkArea
	insets := map[string]float64{
		PanelEdgeBottom: bounds.Y + bounds.Height - (workArea.Y + workArea.Height),
		PanelEdgeTop:    workArea.Y - bounds.Y,
		PanelEdgeLeft:   workArea.X - bounds.X,
		PanelEdgeRight:  bounds.X + bounds.Width - (workArea.X + workArea.Width),
	}

	// Widest strip wins; ties and nothing-reserved (auto-hidden panel, no struts)
	// fall back to the bottom.
	edge := PanelEdgeBottom
	widest := 0.0
	for _, candidate := range []string{PanelEdgeBottom, PanelEdgeTop, PanelEdgeLeft, PanelEdgeRight} {
		if insets[candidate] > widest {
			widest = insets[candidate]
			edge = candidate
		}
	}
	return edge
}

// AnchorPosition is the popover's top-left corner.
func AnchorPosition(input AnchorInput) AnchorPoint {
	display := PickDisplay(&input)
	edge := PanelEdge(*display, input.Platform)
	margin := 0.0
	if input.Platform == "darwin" {
		margin = 8
	}
	area := display.WorkArea
	width, height := input.Size.Width, input.Size.Height
	// Only Linux slides along the panel to the icon; the others corner-anchor.
	var followTray *AnchorRect
	if HasTrayBounds(input.TrayBounds) && input.Platform == "linux" {
		followTray = input.TrayBounds
	}

	var x, y float64

	if edge == PanelEdgeTop || edge == PanelEdgeBottom {
		if followTray != nil {
			x = centerOf(*followTray).X - width/2
		} else {
			x = area.X + area.Width - width - margin
		}
		if edge == PanelEdgeTop {
			y = area.Y + margin
		} else {
			y = area.Y + area.Height - height - margin
		}
	} else {
		if edge == PanelEdgeLeft {
			x = area.X + margin
		} else {
			x = area.X + area.Width - width - margin
		}
		if followTray != nil {
			y = centerOf(*followTray).Y - height/2
		} else {
			y = area.Y + area.Height - height - margin
		}
	}

	return AnchorPoint{
		X: clientkit.JSRound(clamp(x, area.X+margin, area.X+area.Width-width-margin)),
		Y: clientkit.JSRound(clamp(y, area.Y+margin, area.Y+area.Height-height-margin)),
	}
}

// DefaultSamePointTolerance is the drift SamePoint forgives by default, in pixels.
const DefaultSamePointTolerance = 1

// SamePoint reports whether a and b are within tolerance of each other on both axes.
func SamePoint(a, b AnchorPoint, tolerance float64) bool {
	return math.Abs(a.X-b.X) <= tolerance && math.Abs(a.Y-b.Y) <= tolerance
}

// RequestedOzonePlatform reads the backend Electron was told to use, from the
// flag or Electron's env var. env holds only the variables that are set. ok
// is false when nothing was requested.
func RequestedOzonePlatform(env map[string]string, argv []string) (platform string, ok bool) {
	flag, found := "", false
	for _, prefix := range []string{"--ozone-platform=", "--ozone-platform-hint="} {
		for _, arg := range argv {
			if strings.HasPrefix(arg, prefix) {
				flag, found = arg, true
				break
			}
		}
		if found {
			break
		}
	}
	value := ""
	if found {
		// split("=")[1]: the text between the first and second "=".
		value = strings.Split(flag, "=")[1]
	} else if hint, set := env["ELECTRON_OZONE_PLATFORM_HINT"]; set {
		value = hint
	}
	value = clientkit.JSToLower(clientkit.JSTrim(value))
	return value, value != ""
}

// CanAnchorWindow: Wayland hands placement to the compositor, so a client
// cannot put its own window next to the tray; there the app has to be an
// ordinary window instead.
func CanAnchorWindow(env map[string]string, platform string, argv []string) bool {
	if platform != "linux" {
		return true
	}
	requested, _ := RequestedOzonePlatform(env, argv)
	if requested == "x11" || requested == "wayland" {
		return requested == "x11"
	}
	// "auto", and Electron's own default, both pick Wayland in a Wayland session.
	return env["WAYLAND_DISPLAY"] == "" && clientkit.JSToLower(env["XDG_SESSION_TYPE"]) != "wayland"
}
