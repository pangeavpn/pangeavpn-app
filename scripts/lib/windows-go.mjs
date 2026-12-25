// The Go toolchain a Windows arch is built with, where that is not the one
// daemon/go.mod names. scripts/package-windows.mjs builds with it,
// scripts/verify-windows-package.mjs checks for it, and CI tests with it.
//
//   node scripts/lib/windows-go.mjs arm64    prints go1.27.5

import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

// Go before 1.27 does not detect AES instructions on windows/arm64, and there
// encrypts every TLS record in plain Go. The other builds stay on go.mod's.
export const WINDOWS_GO_TOOLCHAINS = { arm64: "go1.27.5" };

/**
 * The environment that makes go use arch's toolchain. go downloads it once,
 * and checks it against sum.golang.org whatever GOSUMDB says.
 */
export function goToolchainEnv(arch) {
  const toolchain = WINDOWS_GO_TOOLCHAINS[arch];
  return toolchain ? { GOTOOLCHAIN: toolchain } : {};
}

/** The Go version a binary was built with, as "go1.27.5", or null. */
export function goVersionOf(binary) {
  // debug/buildinfo: a 32-byte header, then the version behind its length.
  const start = binary.indexOf("\xff Go buildinf:", 0, "latin1");
  if (start < 0 || start + 33 > binary.length || (binary[start + 15] & 2) === 0) {
    return null;
  }
  const length = binary[start + 32];
  if (length >= 0x80 || start + 33 + length > binary.length) {
    return null;
  }
  // "go1.27.5 X:experiment" for a toolchain with experiments on.
  return binary.toString("latin1", start + 33, start + 33 + length).split(" ")[0];
}

export function goVersionProblems(file, arch, label = file) {
  const wanted = WINDOWS_GO_TOOLCHAINS[arch];
  if (!wanted) {
    return [];
  }
  if (!fs.existsSync(file)) {
    return [`${label}: missing`];
  }
  const got = goVersionOf(fs.readFileSync(file));
  return got === wanted ? [] : [`${label}: built with ${got ?? "no Go"}, expected ${wanted} for ${arch}`];
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const toolchain = WINDOWS_GO_TOOLCHAINS[process.argv[2]];
  if (!toolchain) {
    console.error(`no toolchain of its own for ${process.argv[2] ?? "(no arch)"}`);
    process.exit(1);
  }
  console.log(toolchain);
}
