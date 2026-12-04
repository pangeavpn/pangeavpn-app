// Builds daemon/cmd/pangeacore, the C ABI over daemon/desktopcore, for the
// native desktop front ends that cannot link Go directly:
//
//   Windows  pangeacore.dll + pangeacore.h  (c-shared)  -> apps/desktop-windows/native/<arch>/
//   macOS    libpangeacore.a + pangeacore.h (c-archive, universal) -> apps/desktop-macos/Core/build/
//
// Linux's GTK app imports desktopcore as a Go package, so there is nothing to
// build here for it.
//
//   node scripts/build-core.mjs [--arch amd64|arm64]
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const daemonDir = path.join(rootDir, "daemon");
const pkg = "./cmd/pangeacore";
// with_utls matches the daemon build; sing-box compiles uTLS out without it.
const tags = ["-tags", "with_utls"];

const archFlag = process.argv.indexOf("--arch");
// Default to the toolchain's own arch, not Node's: an amd64 Go and C compiler
// on an arm64 host (emulated) cannot cgo-build for arm64.
const goArch = spawnSync("go", ["env", "GOARCH"], { encoding: "utf8", shell: false }).stdout?.trim();
const arch = archFlag > 0 ? process.argv[archFlag + 1] : process.env.GOARCH || goArch || "amd64";

function run(cmd, args, env = {}) {
  const result = spawnSync(cmd, args, {
    cwd: daemonDir,
    stdio: "inherit",
    shell: false,
    env: { ...process.env, CGO_ENABLED: "1", ...env }
  });
  if (result.error || result.status !== 0) {
    console.error(`${cmd} ${args.join(" ")} failed`);
    process.exit(result.status ?? 1);
  }
}

// A cgo build needs a C compiler for the target arch, not the host's: on an
// arm64 machine the amd64 gcc cannot build an arm64 DLL, and the reverse.
// CC wins when set; otherwise the llvm-mingw or mingw-w64 cross compiler
// for the target is used if it is on PATH.
function windowsCC(goarch) {
  if (process.env.CC) return process.env.CC;
  const candidates =
    goarch === "arm64"
      ? ["aarch64-w64-mingw32-clang", "aarch64-w64-mingw32-gcc"]
      : ["x86_64-w64-mingw32-gcc", "x86_64-w64-mingw32-clang", "gcc"];
  for (const cc of candidates) {
    const probe = spawnSync(cc, ["--version"], { stdio: "ignore", shell: false });
    if (!probe.error && probe.status === 0) return cc;
  }
  console.error(`no C compiler for windows/${goarch}: install llvm-mingw or set CC`);
  process.exit(1);
}

if (process.platform === "win32") {
  const outDir = path.join(rootDir, "apps", "desktop-windows", "native", arch);
  fs.mkdirSync(outDir, { recursive: true });
  run("go", ["build", ...tags, "-buildmode=c-shared", "-trimpath", "-o", path.join(outDir, "pangeacore.dll"), pkg], {
    GOOS: "windows",
    GOARCH: arch,
    CC: windowsCC(arch)
  });
  console.log(`built ${path.join(outDir, "pangeacore.dll")}`);
} else if (process.platform === "darwin") {
  const outDir = path.join(rootDir, "apps", "desktop-macos", "Core", "build");
  fs.mkdirSync(outDir, { recursive: true });
  const slices = [];
  for (const goarch of ["arm64", "amd64"]) {
    const out = path.join(outDir, `libpangeacore-${goarch}.a`);
    run("go", ["build", ...tags, "-buildmode=c-archive", "-trimpath", "-o", out, pkg], {
      GOOS: "darwin",
      GOARCH: goarch,
      CGO_CFLAGS: "-mmacosx-version-min=12.0",
      CGO_LDFLAGS: "-mmacosx-version-min=12.0"
    });
    slices.push(out);
  }
  run("lipo", ["-create", "-output", path.join(outDir, "libpangeacore.a"), ...slices]);
  // Both slices emit the same header; keep one under the stable name.
  fs.renameSync(path.join(outDir, "libpangeacore-arm64.h"), path.join(outDir, "pangeacore.h"));
  fs.rmSync(path.join(outDir, "libpangeacore-amd64.h"), { force: true });
  for (const slice of slices) {
    fs.rmSync(slice, { force: true });
  }
  console.log(`built ${path.join(outDir, "libpangeacore.a")} (arm64 + x86_64)`);
} else {
  console.log("Linux links daemon/desktopcore directly; build apps/desktop-linux with `go build` instead.");
}
