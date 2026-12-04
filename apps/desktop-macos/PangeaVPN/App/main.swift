import AppKit

// An AppKit lifecycle rather than a SwiftUI App: the core (main.ts's port)
// decides when the window exists, what it looks like and where it sits, so
// the window is an NSWindow/NSPanel the host service builds, with the
// SwiftUI views hosted inside it.
let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.run()
