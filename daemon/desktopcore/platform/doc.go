// Package platform is what the Electron main process asked Electron and Node
// about the machine it ran on: where its directories are (platformPaths.ts),
// where its bundled resources are (resourcePaths.ts), whether it starts at
// login (loginItem.ts), and where the daemon keeps its token
// (daemonTokenPaths.ts).
//
// Electron's answers (app.getPath, app.getName, app.isPackaged,
// process.resourcesPath, process.execPath) are fields of Host, so tests can
// drive every OS from any OS and a native front end can supply what only it
// knows. DetectHost fills them the way Electron did for this app, so an
// existing install keeps finding its files after the switch to the native
// app.
//
// Paths are built with Node's path module of the machine running the code
// (path.win32 on Windows, path.posix elsewhere), exactly as the TS did: the
// OS in Host chooses the branch, not the path syntax.
//
// The package must not import daemon/desktopcore, which imports it.
package platform
