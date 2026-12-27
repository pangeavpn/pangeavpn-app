// Writes every icon and flag the Electron renderer draws inline as SVG into
// daemon/internal/clientkit/vectors/vectors.json, keyed by name, so each
// native shell renders the same markup (WinUI: SvgImageSource, macOS:
// NSImage, GTK: librsvg) after swapping currentColor and the CSS variables
// for the theme's colours.
//
//   node scripts/export-vectors.mjs          write the JSON
//   node scripts/export-vectors.mjs --check  fail if it is out of date
//
// The renderer stays the source until it is removed; after that the JSON is
// edited directly.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const rendererDir = path.join(rootDir, "apps", "desktop", "src", "renderer");
const outFile = path.join(rootDir, "daemon", "internal", "clientkit", "vectors", "vectors.json");

// index.html's inline <svg> elements, in document order. A changed count
// fails the export so a new icon cannot be silently misnamed.
const HTML_ICONS = [
  "daemonRecoverySignal",
  "daemonRecoveryPermission",
  "themeToggle", // loginThemeToggleBtn
  "settings", // loginSettingsBtn
  "deviceLimitLogo",
  "themeToggle", // themeToggleBtn: same markup as the login one
  "menu",
  "expiredMark",
  "postQuantum",
  "split",
  "inspect",
  "tailscaleDns",
  "regionMore",
  "multihop",
  "serverRotate",
  "settingsNavTransport",
  "settingsNavProvisioning",
  "settingsNavNetwork",
  "settingsNavSplitTunnel",
  "settingsNavStartup",
  "settingsNavNotifications",
  "settingsNavPanic",
  "settingsNavLanguage",
  "settingsNavAppearance",
  "settingsNavUpdate",
  "settingsNavDeveloper",
  "copy",
  "copyDone",
  "externalLink",
  "pickerChevron",
  "pickerChevron",
  "selectChevron",
  "pickerChevron",
  "selectChevron",
  "subpaneBack",
  "subpaneBack",
  "subpaneBack"
];

// index.ts's SVG string constants, by the variable or call site they sit in.
const TS_ICONS = [
  ["check", /const CHECK_SVG =\s*'([^']+)'/],
  ["multihopAuto", /icon\.className = "multihop-chip-auto";\s*icon\.innerHTML =\s*'([^']+)'/],
  ["splitApp", /const SPLIT_APP_GLYPH =\s*'([^']+)'/],
  ["splitFolder", /const SPLIT_FOLDER_GLYPH =\s*'([^']+)'/],
  ["disclosureChevron", /toggle\.innerHTML =\s*'([^']+)'/]
];

const html = fs.readFileSync(path.join(rendererDir, "index.html"), "utf8");
const ts = fs.readFileSync(path.join(rendererDir, "index.ts"), "utf8");
const flagsTs = fs.readFileSync(path.join(rendererDir, "flags.ts"), "utf8");

const errors = [];
const icons = {};

const found = html.match(/<svg[\s\S]*?<\/svg>/g) ?? [];
if (found.length !== HTML_ICONS.length) {
  errors.push(`index.html has ${found.length} inline <svg>, the export names ${HTML_ICONS.length}: update HTML_ICONS`);
}
found.forEach((svg, i) => {
  const name = HTML_ICONS[i];
  const markup = svg.replace(/\s+/g, " ").replace(/> </g, "><");
  if (icons[name] && icons[name] !== markup) errors.push(`${name}: two different index.html icons share the name`);
  icons[name] = markup;
});

for (const [name, re] of TS_ICONS) {
  const m = ts.match(re);
  if (!m) {
    errors.push(`index.ts: ${name} not found`);
    continue;
  }
  icons[name] = m[1];
}

// flags.ts: 30x21 marks keyed by ISO-3166 alpha-2, and the globe shown for an
// unknown country.
const flags = {};
const flagBlock = flagsTs.match(/const FLAGS: Record<string, string> = \{([\s\S]*?)\n\};/);
if (!flagBlock) errors.push("flags.ts: FLAGS not found");
else {
  for (const m of flagBlock[1].matchAll(/^\s*([A-Z]{2}): '([^']*)'/gm)) flags[m[1]] = m[2];
}
const globe = flagsTs.match(/const GLOBE =\s*([\s\S]*?);\r?\n/);
if (!globe) errors.push("flags.ts: GLOBE not found");
const globeInner = globe ? new Function(`return ${globe[1]}`)() : "";

const doc = {
  icons,
  flags: {
    viewBox: "0 0 30 21",
    marks: flags,
    // The globe uses var(--pill-bg) and var(--text-muted): substitute both.
    globe: globeInner
  }
};

if (errors.length) {
  for (const e of errors) console.error(e);
  process.exit(1);
}

const text = JSON.stringify(doc, null, 1) + "\n";
if (process.argv.includes("--check")) {
  if (!fs.existsSync(outFile) || fs.readFileSync(outFile, "utf8") !== text) {
    console.error(`${path.relative(rootDir, outFile)} is out of date: run node scripts/export-vectors.mjs`);
    process.exit(1);
  }
} else {
  fs.mkdirSync(path.dirname(outFile), { recursive: true });
  fs.writeFileSync(outFile, text);
  console.log(`wrote ${path.relative(rootDir, outFile)} (${Object.keys(icons).length} icons, ${Object.keys(flags).length} flags)`);
}
