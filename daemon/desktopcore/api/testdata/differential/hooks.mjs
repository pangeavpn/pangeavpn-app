// Resolve hook for the recorder: electron and three of pangeaApiClient's
// own imports go to the stubs beside this file, and the extensionless
// relative imports the app's bundler allowed get their .ts back.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const stub = (name) => pathToFileURL(path.join(here, name)).href;
const clientStubs = {
  "./secureChannel": stub("stub-secureChannel.mjs"),
  "./hubTransport": stub("stub-hubTransport.mjs"),
  "./deadDrop": stub("stub-deadDrop.mjs")
};

export async function resolve(specifier, context, nextResolve) {
  if (specifier === "electron") return { url: stub("stub-electron.mjs"), shortCircuit: true };
  const parent = context.parentURL ?? "";
  if (parent.endsWith("/src/main/pangeaApiClient.ts") && clientStubs[specifier]) {
    return { url: clientStubs[specifier], shortCircuit: true };
  }
  if ((specifier.startsWith("./") || specifier.startsWith("../")) && !path.extname(specifier) && parent.startsWith("file:")) {
    const candidate = new URL(`${specifier}.ts`, parent);
    if (fs.existsSync(fileURLToPath(candidate))) return nextResolve(candidate.href, context);
  }
  return nextResolve(specifier, context);
}
