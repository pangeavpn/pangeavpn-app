// Copies the renderer's index.html into the Go presenter
// (daemon/desktopcore/ui), which embeds it as its element tree.
//
//   node scripts/export-ui-html.mjs          write the copy
//   node scripts/export-ui-html.mjs --check  fail if the copy is out of date
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const src = path.join(rootDir, "apps", "desktop", "src", "renderer", "index.html");
const dst = path.join(rootDir, "daemon", "desktopcore", "ui", "index.html");
const text = fs.readFileSync(src, "utf8");
if (process.argv.includes("--check")) {
  if (!fs.existsSync(dst) || fs.readFileSync(dst, "utf8") !== text) {
    console.error(`${path.relative(rootDir, dst)} is out of date: run node scripts/export-ui-html.mjs`);
    process.exit(1);
  }
} else {
  fs.writeFileSync(dst, text);
  console.log(`wrote ${path.relative(rootDir, dst)}`);
}
