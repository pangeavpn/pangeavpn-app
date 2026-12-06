import { spawnSync } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Downloads url to dst, keeping it only with the pinned SHA-256. curl writes
// beside dst (HTTPS only, redirects included) and the file takes dst's name
// once its hash is checked, so nothing unverified is ever at dst. Throws on a
// failed download or another hash; what was fetched is removed.
export function downloadPinned(url, sha256, dst, { mode } = {}) {
  fs.mkdirSync(path.dirname(dst), { recursive: true });
  const part = `${dst}.part`;
  fs.rmSync(part, { force: true });
  try {
    const curl = spawnSync(
      "curl",
      ["-fsSL", "--retry", "3", "--proto", "=https", "--proto-redir", "=https", "-o", part, url],
      { stdio: ["ignore", "inherit", "inherit"], shell: false }
    );
    if (curl.error) throw new Error(`${url}: curl: ${curl.error.message}`);
    if (curl.status !== 0) throw new Error(`${url}: curl exited ${curl.status ?? curl.signal}`);
    const got = sha256File(part);
    if (got !== sha256) throw new Error(`${url}: sha256 ${got}, expected ${sha256}`);
    if (mode !== undefined) fs.chmodSync(part, mode);
    fs.renameSync(part, dst);
  } finally {
    fs.rmSync(part, { force: true });
  }
  return dst;
}

export function sha256File(file) {
  return crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");
}
