// Package host is what the main-process port needs from the operating
// system: the parts of Electron's BrowserWindow, Tray, Menu, Notification,
// globalShortcut, dialog, shell, screen and app that main.ts calls. The
// main-process code stays in Go, line for line, and calls Host where
// main.ts called Electron. Each native shell (WinUI, AppKit, GTK) carries
// the calls out.
//
// Remote implements Host over the core's event queue: a call goes to the
// shell as a "host.call" event, and the shell answers with the core method
// "host.reply". Things the OS does on its own (a tray click, the window
// losing focus, a notification clicked) come back through "host.event".
package host

// Rect is a rectangle in screen DIPs, as Electron's Rectangle.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Point is a screen position in DIPs.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Display is one monitor, as Electron's Display.
type Display struct {
	ID          int64   `json:"id"`
	Bounds      Rect    `json:"bounds"`
	WorkArea    Rect    `json:"workArea"`
	ScaleFactor float64 `json:"scaleFactor"`
}

// WindowOptions are the BrowserWindow options main.ts passes.
type WindowOptions struct {
	Width  int  `json:"width"`
	Height int  `json:"height"`
	X      *int `json:"x,omitempty"`
	Y      *int `json:"y,omitempty"`
	Center bool `json:"center"`
	// Frame false is the anchored popover: no title bar or border.
	Frame bool `json:"frame"`
	// UseContentSize: Width and Height are the client area, not the frame.
	UseContentSize bool `json:"useContentSize"`
	Resizable      bool `json:"resizable"`
	SkipTaskbar    bool `json:"skipTaskbar"`
	AlwaysOnTop    bool `json:"alwaysOnTop"`
	// Panel is macOS's NSPanel, which can join another app's fullscreen Space.
	Panel    bool   `json:"panel"`
	IconPath string `json:"iconPath,omitempty"`
}

// WindowState is what main.ts asks a window: isVisible, isFocused,
// isMinimized; Exists is false once the window is destroyed.
type WindowState struct {
	Exists    bool `json:"exists"`
	Visible   bool `json:"visible"`
	Focused   bool `json:"focused"`
	Minimized bool `json:"minimized"`
}

// MenuItem is one entry of a tray context menu or the application menu. ID
// comes back in a "tray.menu" (or "app.menu") event when the item is
// clicked. Role is an Electron menu role ("about", "undo", "copy", ...)
// the shell carries out itself; Accelerator is an Electron accelerator
// string; Submenu nests (application menu only).
type MenuItem struct {
	ID          string     `json:"id,omitempty"`
	Label       string     `json:"label,omitempty"`
	Enabled     bool       `json:"enabled"`
	Separator   bool       `json:"separator,omitempty"`
	Role        string     `json:"role,omitempty"`
	Accelerator string     `json:"accelerator,omitempty"`
	Submenu     []MenuItem `json:"submenu,omitempty"`
}

// Notification is an OS notification. ID comes back in a
// "notification.click" event.
type Notification struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Silent   bool   `json:"silent"`
	IconPath string `json:"iconPath,omitempty"`
}

// FileFilter is one entry of an open dialog's filters.
type FileFilter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

// OpenDialogOptions are dialog.showOpenDialog's options. Properties are
// Electron's: openFile, openDirectory, treatPackageAsDirectory, ...
type OpenDialogOptions struct {
	Title       string       `json:"title,omitempty"`
	DefaultPath string       `json:"defaultPath,omitempty"`
	ButtonLabel string       `json:"buttonLabel,omitempty"`
	Properties  []string     `json:"properties,omitempty"`
	Filters     []FileFilter `json:"filters,omitempty"`
}

// OpenDialogResult is dialog.showOpenDialog's answer.
type OpenDialogResult struct {
	Canceled  bool     `json:"canceled"`
	FilePaths []string `json:"filePaths"`
}

// ShortcutLink is shell.readShortcutLink's answer (Windows .lnk files).
type ShortcutLink struct {
	Target         string `json:"target"`
	Cwd            string `json:"cwd,omitempty"`
	Args           string `json:"args,omitempty"`
	AppUserModelID string `json:"appUserModelId,omitempty"`
}

// Host is the OS surface main.ts used. Methods that return nothing are
// fire-and-forget: the shell applies them in order, and the call does not
// wait for it. Methods that return a value wait for the shell's answer.
type Host interface {
	// BrowserWindow. There is one window, the app's.
	CreateWindow(opts WindowOptions)
	SetWindowBounds(r Rect)
	SetWindowPosition(x, y int)
	WindowPosition() Point
	SetWindowOpacity(opacity float64)
	ShowWindow()
	HideWindow()
	FocusWindow()
	RestoreWindow()
	WindowState() WindowState
	SetVisibleOnAllWorkspaces(visible bool)
	// DestroyWindow closes the window for good (a close main did not prevent).
	DestroyWindow()
	// InstallSecurityGuards is the web-contents lockdown main.ts installed:
	// deny new windows (sending "window.open" {url} instead, which main may
	// open externally), block navigation away from the app's own pages,
	// refuse embedded webviews, deny every permission request, and reject
	// certificate errors.
	InstallSecurityGuards()

	// screen.
	CursorScreenPoint() Point
	PrimaryDisplay() Display
	AllDisplays() []Display

	// Tray and its context menu.
	CreateTray(iconPath, toolTip string)
	SetTrayImage(iconPath string)
	SetTrayToolTip(text string)
	SetTrayMenu(items []MenuItem)
	TrayBounds() Rect
	DestroyTray()

	// Notification.
	NotificationsSupported() bool
	ShowNotification(n Notification)

	// globalShortcut, with Electron accelerator strings ("CommandOrControl+Shift+X").
	RegisterShortcut(accelerator string) bool
	UnregisterShortcut(accelerator string)
	IsShortcutRegistered(accelerator string) bool

	// dialog and shell.
	ShowOpenDialog(opts OpenDialogOptions) OpenDialogResult
	OpenExternal(url string) error
	// OpenPath returns "" on success, else the error text, as shell.openPath.
	OpenPath(path string) string
	ReadShortcutLink(path string) (ShortcutLink, error)

	// app.
	// FileIcon is app.getFileIcon(path, {size}) as a PNG data URL.
	FileIcon(path string, size string) (string, error)
	Locale() string
	SetAppUserModelID(id string)
	FocusApp()
	Quit()
	Relaunch(args []string)
	// SetDockVisible and SetDockIcon are macOS's app.dock; elsewhere no-ops.
	SetDockVisible(visible bool)
	SetDockIcon(iconPath string)
	// DockVisible is app.dock.isVisible(); false where there is no dock.
	DockVisible() bool
	// SetOpenAtLogin and OpenAtLogin are the macOS login item (SMAppService
	// .mainApp), what app.setLoginItemSettings / getLoginItemSettings
	// reached there: platform.MacLoginService. Windows and Linux keep their
	// login item in the core and never call them.
	SetOpenAtLogin(enabled bool) error
	OpenAtLogin() (bool, error)
	// OpenedAtLogin is app.getLoginItemSettings().wasOpenedAtLogin: the
	// launch was the login item's. macOS only (elsewhere --hidden says so).
	OpenedAtLogin() bool
	// SetApplicationMenu is Menu.setApplicationMenu; nil removes the menu.
	// Item clicks arrive as "app.menu" {id}.
	SetApplicationMenu(items []MenuItem)
}

// Event kinds the shell sends through "host.event".
const (
	EventTrayClick         = "tray.click"         // {}
	EventTrayMenu          = "tray.menu"          // {id}
	EventWindowBlur        = "window.blur"        // {}
	EventWindowFocus       = "window.focus"       // {}
	EventWindowShow        = "window.show"        // {}
	EventWindowHide        = "window.hide"        // {}
	EventWindowClose       = "window.close"       // {}: the shell kept the window; main decides
	EventWindowMove        = "window.move"        // {}
	EventWindowKey         = "window.key"         // {key, control, shift, alt, meta}: keyDown before the UI sees it
	EventNotificationClick = "notification.click" // {id}
	EventShortcut          = "shortcut"           // {accelerator}
	EventSecondInstance    = "app.secondInstance" // {argv}
	EventOpenURL           = "app.openUrl"        // {url}: a pangeavpn:// link
	EventDisplaysChanged   = "screen.changed"     // {}
	EventPowerResume       = "power.resume"       // {}
	EventPowerSuspend      = "power.suspend"      // {}
	EventBeforeQuit        = "app.beforeQuit"     // {}
	EventActivate          = "app.activate"       // {}: macOS re-activation (a Dock click)
	EventAppMenu           = "app.menu"           // {id}: an application menu item
	EventWindowOpen        = "window.open"        // {url}: the page asked for a new window
)

// Event is something the OS did, as the shell reports it.
type Event struct {
	Kind string         `json:"kind"`
	Data map[string]any `json:"data,omitempty"`
}
