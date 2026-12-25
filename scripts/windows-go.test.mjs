// node --test scripts/windows-go.test.mjs
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { WINDOWS_GO_TOOLCHAINS, goToolchainEnv, goVersionOf, goVersionProblems } from "./lib/windows-go.mjs";

// What the linker writes into every Go binary, somewhere in its data.
function binaryBuiltWith(version) {
  const header = Buffer.alloc(32);
  header.write("\xff Go buildinf:", "latin1");
  header[14] = 8;
  header[15] = 2;
  return Buffer.concat([Buffer.alloc(100, 1), header, Buffer.from([version.length]), Buffer.from(version), Buffer.alloc(50)]);
}

test("only arm64 leaves go.mod's toolchain", () => {
  assert.deepEqual(Object.keys(WINDOWS_GO_TOOLCHAINS), ["arm64"]);
  assert.deepEqual(goToolchainEnv("arm64"), { GOTOOLCHAIN: WINDOWS_GO_TOOLCHAINS.arm64 });
  assert.deepEqual(goToolchainEnv("x64"), {});
});

test("a binary's Go version is read from its build info", () => {
  assert.equal(goVersionOf(binaryBuiltWith("go1.27.5")), "go1.27.5");
  assert.equal(goVersionOf(binaryBuiltWith("go1.27.5 X:jsonv2")), "go1.27.5");
  assert.equal(goVersionOf(Buffer.from("not a Go binary")), null);
  assert.equal(goVersionOf(binaryBuiltWith("go1.27.5").subarray(0, 134)), null);
});

test("an arm64 binary from another toolchain is refused", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "windows-go-"));
  try {
    const file = path.join(dir, "PangeaDaemon.exe");
    fs.writeFileSync(file, binaryBuiltWith(WINDOWS_GO_TOOLCHAINS.arm64));
    assert.deepEqual(goVersionProblems(file, "arm64"), []);
    fs.writeFileSync(file, binaryBuiltWith("go1.26.12"));
    assert.match(goVersionProblems(file, "arm64", "daemon")[0], /^daemon: built with go1\.26\.12, expected go1\.27/);
    assert.deepEqual(goVersionProblems(file, "x64"), []);
    assert.equal(goVersionProblems(path.join(dir, "none.exe"), "arm64").length, 1);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
