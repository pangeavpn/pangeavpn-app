// Writes the Electron app's string catalogues as JSON for the Go core
// (daemon/internal/clientkit/i18n), which serves them to the native shells.
//
//   node scripts/export-i18n.mjs          write the JSON
//   node scripts/export-i18n.mjs --check  fail if the JSON is out of date
//
// The TS catalogues stay the source until the Electron renderer is removed;
// after that the JSON is edited directly.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const appDir = path.join(rootDir, "apps", "desktop");
const outDir = path.join(rootDir, "daemon", "internal", "clientkit", "i18n");
const LOCALES = ["en", "es", "fr", "ru", "uk", "zh", "ar", "fa"];

// Same evaluation as apps/desktop/scripts/verify-i18n.mjs.
function evalObjectLiteral(source, varName) {
  let body = source.replace(/^\s*import[^\n]*\n/gm, "");
  body = body.replace(new RegExp(`export const ${varName}\\s*=\\s*`), "return ");
  body = body.replace(/\ssatisfies\s+\w+/g, "").replace(/\sas const/g, "");
  return new Function(body)();
}

const renderer = {};
for (const code of LOCALES) {
  renderer[code] = evalObjectLiteral(fs.readFileSync(path.join(appDir, "src/renderer/i18n/locales", `${code}.ts`), "utf8"), code);
}
const main = {};
const mainSrc = fs.readFileSync(path.join(appDir, "src/main/i18n/index.ts"), "utf8");
for (const m of mainSrc.matchAll(/const (\w+): MainMessages = (\{[\s\S]*?\n\});/g)) {
  main[m[1]] = new Function(`return ${m[2]}`)();
}

const files = {
  "catalog.json": JSON.stringify(renderer, null, 1) + "\n",
  "main.json": JSON.stringify(main, null, 1) + "\n"
};
const check = process.argv.includes("--check");
let stale = false;
for (const [name, text] of Object.entries(files)) {
  const file = path.join(outDir, name);
  if (check) {
    if (!fs.existsSync(file) || fs.readFileSync(file, "utf8") !== text) {
      console.error(`${path.relative(rootDir, file)} is out of date: run node scripts/export-i18n.mjs`);
      stale = true;
    }
  } else {
    fs.writeFileSync(file, text);
    console.log(`wrote ${path.relative(rootDir, file)}`);
  }
}
process.exit(stale ? 1 : 0);
