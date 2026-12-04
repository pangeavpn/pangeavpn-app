// Resolve hooks for the recorder, synchronous so module loading never
// interleaves with the app's own macrotasks: electron goes to
// stub-electron.mjs, every main-process module that reaches outside the
// process goes to stubs.mjs, and the extensionless relative imports the
// app's bundler allowed get their .ts back. A "?real" import is left alone.
import fs from "node:fs";
import { registerHooks } from "node:module";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const stub = (name) => pathToFileURL(path.join(here, name)).href;

const stubbed = new Set([
  "daemonClient", "appCatalog", "daemonProcess", "platformPaths", "resourcePaths", "auth", "secureStore",
  "pangeaApiClient", "autoUpdater", "loginItem", "networkWatcher", "settingsFile", "logFileSink",
  "diagnosticsReport", "hostSnapshot", "diagnosticsUpload", "diagnosticsSpool", "desktopLink",
  "loopbackCallback", "panicWipe"
]);

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier === "electron") return { url: stub("stub-electron.mjs"), shortCircuit: true };
    const parent = context.parentURL ?? "";
    let target = specifier;
    if ((specifier.startsWith("./") || specifier.startsWith("../")) && !path.extname(specifier) && parent.startsWith("file:")) {
      const candidate = new URL(`${specifier}.ts`, parent);
      const index = new URL(`${specifier}/index.ts`, parent);
      if (fs.existsSync(fileURLToPath(candidate))) target = candidate.href;
      else if (fs.existsSync(fileURLToPath(index))) target = index.href;
    }
    const resolved = nextResolve(target, context);
    if (parent.startsWith(pathToFileURL(here).href) || resolved.url.includes("?real")) return resolved;
    const m = /\/src\/main\/([A-Za-z]+)\.ts$/.exec(resolved.url);
    if (m && stubbed.has(m[1])) return { url: stub("stubs.mjs"), shortCircuit: true };
    return resolved;
  }
});
