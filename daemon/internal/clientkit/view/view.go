// Package view holds the presenter logic of the desktop UI: the renderer's
// pure helpers (apps/desktop/src/renderer) and the main process's tray
// placement and hint logic, ported so the SwiftUI, WinUI and GTK front ends
// share one implementation and cannot drift apart. The Electron tests run
// against it unchanged (apps/desktop/conformance), so every function keeps
// its TypeScript behaviour.
//
// Functions that produced user-facing copy through the renderer's `t` take a
// Translate and return the same i18n keys and parameters the TypeScript
// passed, in the same order, so each front end keeps its own catalogue.
package view
