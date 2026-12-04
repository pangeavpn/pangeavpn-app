// npm run test:conformance — builds daemon/cmd/pangeacore-conformance and
// runs the Electron app's own test files, unchanged, with each ported module
// swapped for its Go-backed adapter (see ported.json and hooks.mjs).
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const conformanceDir = path.dirname(fileURLToPath(import.meta.url));
const desktopDir = path.dirname(conformanceDir);
const rootDir = path.resolve(desktopDir, "..", "..");
const daemonDir = path.join(rootDir, "daemon");
const binDir = path.join(rootDir, ".cache", "conformance");
const bin = path.join(binDir, process.platform === "win32" ? "pangeacore-conformance.exe" : "pangeacore-conformance");

fs.mkdirSync(binDir, { recursive: true });
const build = spawnSync("go", ["build", "-tags", "with_utls", "-o", bin, "./cmd/pangeacore-conformance"], {
  cwd: daemonDir,
  stdio: "inherit",
  shell: false
});
if (build.error || build.status !== 0) {
  console.error("could not build pangeacore-conformance");
  process.exit(build.status ?? 1);
}

const { modules } = JSON.parse(fs.readFileSync(path.join(conformanceDir, "ported.json"), "utf8"));
const tests = [...new Set(modules.flatMap((m) => m.tests))];
for (const m of modules) {
  console.log(`conformance: ${m.module} -> ${m.go} [${m.goMethods.join(", ")}]`);
}

const run = spawnSync(
  process.execPath,
  [
    "--import",
    "./conformance/register.mjs",
    "--test",
    "--disable-warning=MODULE_TYPELESS_PACKAGE_JSON",
    ...tests
  ],
  { cwd: desktopDir, stdio: "inherit", shell: false, env: { ...process.env, PANGEA_CONFORMANCE_BIN: bin } }
);
process.exit(run.status ?? 1);
