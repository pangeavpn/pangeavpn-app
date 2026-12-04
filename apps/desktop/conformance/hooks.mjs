// Module resolve hook for the conformance run: an import of a ported module
// from anywhere outside conformance/ resolves to its Go-backed adapter, so
// the old test file runs unchanged against daemon/desktopcore. The adapter
// itself still reaches the original module (to reuse its error classes and
// the methods not yet ported).
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const conformanceDir = path.dirname(fileURLToPath(import.meta.url));
const desktopDir = path.dirname(conformanceDir);
const portedDir = path.join(conformanceDir, "ported");
const modules = fs
  .readdirSync(portedDir)
  .filter((name) => name.endsWith(".json"))
  .map((name) => JSON.parse(fs.readFileSync(path.join(portedDir, name), "utf8")));

const redirects = new Map(
  modules.map((m) => [
    pathToFileURL(path.join(desktopDir, m.module)).href,
    pathToFileURL(path.join(conformanceDir, m.adapter)).href
  ])
);

export async function resolve(specifier, context, nextResolve) {
  const resolved = await nextResolve(specifier, context);
  const target = redirects.get(resolved.url);
  const fromAdapter = context.parentURL?.startsWith(pathToFileURL(conformanceDir).href);
  if (target && !fromAdapter) {
    return { ...resolved, url: target };
  }
  return resolved;
}
