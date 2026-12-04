// Writes the expected output of the renderer's two Intl date/time calls, as
// computed by Node's ICU, for the Go port in daemon/desktopcore/ui/intl:
//
//   new Date(x).toLocaleDateString(locale, { year: "numeric", month: "short", day: "numeric" })
//   new Date(x).toLocaleTimeString(locale)
//
//   node scripts/export-intl-fixtures.mjs          write daemon/desktopcore/ui/intl/testdata/fixtures.json
//   node scripts/export-intl-fixtures.mjs --check  fail if the JSON is out of date
//
// Each case stores wall-clock components and the strings Node produces for
// them with timeZone "UTC" on the matching UTC instant, so the file does not
// depend on the zone it was generated in. The script also checks that the
// renderer's plain calls (local zone, no timeZone option) give the same
// strings for the same wall clock. Output depends on the ICU version
// (node -p process.versions.icu); update the note in intl.go on regeneration.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outFile = path.join(rootDir, "daemon", "desktopcore", "ui", "intl", "testdata", "fixtures.json");
const LOCALES = ["en", "es", "fr", "ru", "uk", "zh", "ar", "fa"];
const DATE_OPTS = { year: "numeric", month: "short", day: "numeric" };

const TIMES = [
  [0, 0, 0], [0, 5, 7], [9, 30, 0], [9, 4, 59], [11, 59, 59], [12, 0, 0],
  [12, 34, 56], [13, 1, 2], [13, 45, 10], [21, 45, 30], [23, 0, 1], [23, 59, 59]
];

const key = (c) => c.join(",");
const instants = new Map(); // key -> {at, locales}
let t = 0;
function add(y, mo, d, locales) {
  const at = [y, mo, d, ...TIMES[t++ % TIMES.length]];
  const k = key([y, mo, d]);
  if (!instants.has(k)) instants.set(k, { at, locales });
}

// Every month of 2025-2030, alternating single- and double-digit days.
for (let y = 2025; y <= 2030; y++) {
  for (let mo = 1; mo <= 12; mo++) {
    add(y, mo, (y + mo) % 2 === 0 ? 1 + ((y + mo) % 9) : 10 + ((y * mo) % 19), LOCALES);
  }
}
// Around the Persian new year (Nowruz falls on March 20 or 21).
for (let y = 2025; y <= 2030; y++) {
  for (let d = 19; d <= 22; d++) add(y, 3, d, LOCALES);
}
// First and last day of every Persian month in 2025-2030, for "fa": this pins
// every month length, Esfand 30 in leap years included.
const persian = new Intl.DateTimeFormat("en-u-ca-persian", { day: "numeric", timeZone: "UTC" });
for (let ms = Date.UTC(2025, 0, 1); ms <= Date.UTC(2030, 11, 31); ms += 86400000) {
  if (persian.format(new Date(ms)) !== "1") continue;
  for (const day of [new Date(ms), new Date(ms - 86400000)]) {
    add(day.getUTCFullYear(), day.getUTCMonth() + 1, day.getUTCDate(), ["fa"]);
  }
}

const cases = [];
for (const { at, locales } of [...instants.values()].sort((a, b) => key(a.at).localeCompare(key(b.at), "en", { numeric: true }))) {
  const [y, mo, d, h, mi, s] = at;
  const utc = new Date(Date.UTC(y, mo - 1, d, h, mi, s));
  const local = new Date(y, mo - 1, d, h, mi, s);
  const localOK = local.getFullYear() === y && local.getMonth() === mo - 1 && local.getDate() === d &&
    local.getHours() === h && local.getMinutes() === mi && local.getSeconds() === s;
  for (const locale of locales) {
    const date = utc.toLocaleDateString(locale, { ...DATE_OPTS, timeZone: "UTC" });
    const time = utc.toLocaleTimeString(locale, { timeZone: "UTC" });
    // The renderer's plain calls in the local zone must agree (skipped only
    // when the wall clock does not exist locally, i.e. a DST gap).
    if (localOK) {
      const ld = local.toLocaleDateString(locale, DATE_OPTS);
      const lt = local.toLocaleTimeString(locale);
      if (ld !== date || lt !== time) {
        throw new Error(`${locale} ${at}: local ${JSON.stringify([ld, lt])} != UTC ${JSON.stringify([date, time])}`);
      }
    }
    cases.push({ locale, at, date, time });
  }
}

const text = `{\n "icu": ${JSON.stringify(process.versions.icu)},\n "cases": [\n` +
  cases.map((c) => "  " + JSON.stringify(c)).join(",\n") + "\n ]\n}\n";

if (process.argv.includes("--check")) {
  if (!fs.existsSync(outFile) || fs.readFileSync(outFile, "utf8") !== text) {
    console.error(`${path.relative(rootDir, outFile)} is out of date: run node scripts/export-intl-fixtures.mjs`);
    process.exit(1);
  }
} else {
  fs.mkdirSync(path.dirname(outFile), { recursive: true });
  fs.writeFileSync(outFile, text);
  console.log(`wrote ${path.relative(rootDir, outFile)} (${cases.length} cases)`);
}
