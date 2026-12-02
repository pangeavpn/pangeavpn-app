import assert from "node:assert/strict";
import test from "node:test";
import { mkdtempSync, mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import {
  SECTION_MAX_BYTES,
  TOTAL_MAX_BYTES,
  collectDiagnostics,
  normalizeNote,
  type DiagnosticsSources
} from "./diagnosticsReport.ts";

function scratch(): string {
  return mkdtempSync(path.join(tmpdir(), "pangea-diag-"));
}

function sources(over: Partial<DiagnosticsSources> = {}): DiagnosticsSources {
  const root = scratch();
  return {
    appVersion: "0.7.1",
    platform: "darwin",
    arch: "arm64",
    osRelease: "24.5.0",
    logDir: root,
    appSupportDir: root,
    crashDumpsDir: path.join(root, "Crashpad"),
    logFileName: "pangeavpn.log",
    now: new Date("2026-09-13T10:00:00.000Z"),
    ...over
  };
}

function section(payload: { sections: { name: string; text: string }[] }, name: string): string {
  const found = payload.sections.find((s) => s.name === name);
  assert.ok(found, `missing section ${name}`);
  return found.text;
}

test("carries the environment fields the hub contract names", async () => {
  const payload = await collectDiagnostics(sources());
  assert.equal(payload.appVersion, "0.7.1");
  assert.equal(payload.platform, "darwin");
  assert.equal(payload.arch, "arm64");
  assert.equal(payload.osRelease, "24.5.0");
  assert.equal(payload.createdAt, "2026-09-13T10:00:00.000Z");
  assert.equal(payload.note, undefined);
});

test("reads the frontend log and its single rollover, redacted", async () => {
  const src = sources();
  writeFileSync(path.join(src.logDir, "pangeavpn.log"), "connect failed for 8.8.8.8\n");
  writeFileSync(path.join(src.logDir, "pangeavpn.log.1"), "older line ok\n");
  const payload = await collectDiagnostics(src);
  assert.match(section(payload, "app.log"), /connect failed for \[redacted:ipv4\]/);
  assert.match(section(payload, "app.log.1"), /older line ok/);
});

test("a missing or unreadable file becomes a section that says so, never a throw", async () => {
  const payload = await collectDiagnostics(sources());
  assert.match(section(payload, "daemon.log"), /^<daemon\.log not present>$/);
  assert.match(section(payload, "daemon-elevated.log"), /not present/);
  assert.match(section(payload, "crash-dumps"), /not present/);
});

test("the daemon's log ring is fetched over its API and redacted", async () => {
  const payload = await collectDiagnostics(
    sources({
      daemonRing: async () => [
        { ts: Date.UTC(2026, 8, 13, 9, 59, 0), level: "warn", source: "daemon", msg: "reality: tunnel came up but did not carry traffic: 1.1.1.1: i/o timeout" }
      ]
    })
  );
  const text = section(payload, "daemon-ring");
  assert.match(text, /^2026-09-13T09:59:00\.000Z \[warn\] \[daemon\] reality: tunnel came up/);
  assert.match(text, /\[redacted:ipv4\]: i\/o timeout/);
});

test("a daemon that does not answer leaves a ring section that says why", async () => {
  const payload = await collectDiagnostics(
    sources({ daemonRing: async () => { throw new Error("daemon request timeout (GET /logs)"); } })
  );
  assert.match(section(payload, "daemon-ring"), /^<daemon-ring unavailable: daemon request timeout/);
  assert.match(section(await collectDiagnostics(sources()), "daemon-ring"), /not collected/);
});

test("crash dumps contribute names, sizes and times but never their bytes", async () => {
  const src = sources();
  mkdirSync(src.crashDumpsDir, { recursive: true });
  writeFileSync(path.join(src.crashDumpsDir, "9f2c.dmp"), Buffer.from([0x4d, 0x44, 0x4d, 0x50, 0x00]));
  const text = section(await collectDiagnostics(src), "crash-dumps");
  assert.match(text, /9f2c\.dmp\t5 bytes\t\d{4}-/);
  assert.ok(!text.includes("MDMP"));
});

test("each section is capped to its own tail", async () => {
  const src = sources();
  writeFileSync(path.join(src.logDir, "pangeavpn.log"), "x".repeat(SECTION_MAX_BYTES * 2));
  const text = section(await collectDiagnostics(src), "app.log");
  assert.match(text, /^\[\.\.\.truncated, showing last \d+ bytes of \d+\]/);
  assert.ok(Buffer.byteLength(text) < SECTION_MAX_BYTES + 200);
});

test("the whole payload stays under the total budget", async () => {
  const src = sources();
  writeFileSync(path.join(src.logDir, "pangeavpn.log"), "a".repeat(SECTION_MAX_BYTES));
  writeFileSync(path.join(src.logDir, "pangeavpn.log.1"), "b".repeat(SECTION_MAX_BYTES));
  writeFileSync(path.join(src.appSupportDir, "daemon.log"), "c".repeat(SECTION_MAX_BYTES));
  writeFileSync(path.join(src.appSupportDir, "daemon-elevated.log"), "d".repeat(SECTION_MAX_BYTES));
  const payload = await collectDiagnostics(src);
  const total = payload.sections.reduce((sum, s) => sum + s.bytes, 0);
  assert.ok(total <= TOTAL_MAX_BYTES, `total ${total}`);
  for (const s of payload.sections) {
    assert.equal(s.bytes, Buffer.byteLength(s.text));
  }
});

test("a huge note is bounded before redaction, so it stays fast", () => {
  const started = Date.now();
  const note = normalizeNote("a".repeat(200_000) + "@example.com");
  assert.equal(note?.length, 500);
  assert.ok(Date.now() - started < 2000, `took ${Date.now() - started} ms`);
});

test("the user note is trimmed, length-capped and redacted", async () => {
  assert.equal(normalizeNote("   "), undefined);
  assert.equal(normalizeNote(undefined), undefined);
  assert.equal(normalizeNote(" cannot sign in "), "cannot sign in");
  assert.equal(normalizeNote("mail me at dana@example.com"), "mail me at [redacted:email]");
  assert.equal(normalizeNote("z".repeat(900))?.length, 500);
  const payload = await collectDiagnostics(sources({ note: "stuck on connecting" }));
  assert.equal(payload.note, "stuck on connecting");
});

test("the note is cut on code points, never through a surrogate pair", () => {
  assert.equal(Array.from(normalizeNote("é".repeat(900)) ?? "").length, 500);
  const emoji = normalizeNote("\u{1F600}".repeat(900)) ?? "";
  assert.equal(Array.from(emoji).length, 500);
  assert.ok(!/[\uD800-\uDFFF]/u.test(emoji), "split a surrogate pair");
});

test("the note is redacted before it is cut, so a cut never leaves part of a number", () => {
  const account = "K7M2-Q9X4-C8V1-B6N3-R5T0-W2Y7";
  for (let pad = 470; pad <= 500; pad++) {
    const got = normalizeNote(`${"a".repeat(pad - 1)} ${account} thanks`) ?? "";
    assert.ok(Array.from(got).length <= 500, `pad ${pad}: ${Array.from(got).length} code points`);
    for (const piece of ["K7M2", "Q9X4", "W2Y7", "K7M", "K7"]) {
      assert.ok(!got.includes(piece), `pad ${pad}: leaked ${piece} in: ${got}`);
    }
    const open = got.lastIndexOf("[");
    assert.ok(open < 0 || got.includes("]", open), `pad ${pad}: ends in a partial marker: ${got.slice(open)}`);
    assert.equal(got, got.trimEnd(), `pad ${pad}: ends in whitespace`);
  }
  assert.equal(normalizeNote(`my number ${account}`), "my number [redacted:accountNumber]");
  assert.equal(normalizeNote("see [log] and [redact"), "see [log] and [redact");
});

test("a host snapshot lands in its own section, redacted", async () => {
  const payload = await collectDiagnostics(
    sources({ hostSnapshot: async () => "fw | Example Firewall | state=266240\nRunning | nordvpn-service | 1.2.3.4" })
  );
  const text = section(payload, "host");
  assert.match(text, /fw \| Example Firewall/);
  assert.match(text, /nordvpn-service \| \[redacted:ipv4\]/);
});

test("no host collector leaves a host section that says so", async () => {
  const payload = await collectDiagnostics(sources());
  assert.match(section(payload, "host"), /^<host not collected on this platform>$/);
});

test("a host collector that fails becomes a section with the reason", async () => {
  const payload = await collectDiagnostics(
    sources({
      hostSnapshot: async () => {
        throw new Error("powershell.exe ENOENT");
      }
    })
  );
  assert.match(section(payload, "host"), /^<host unavailable: powershell\.exe ENOENT>$/);
});

test("the network survey lands right after the host, with addresses redacted and names kept", async () => {
  const payload = await collectDiagnostics(
    sources({
      hostSnapshot: async () => "host",
      networkSurvey: async () =>
        'au-sydney-1:\n  wss syd1.node.example at 203.0.113.7:8443: certificate from "Zscaler Intermediate Root CA", trusted by the system'
    })
  );
  const names = payload.sections.map((s) => s.name);
  assert.equal(names.indexOf("survey"), names.indexOf("host") + 1);
  const text = section(payload, "survey");
  assert.match(text, /wss syd1\.node\.example at \[redacted:ipv4\]:8443/);
  assert.match(text, /Zscaler Intermediate Root CA/);
});

test("a survey that fails, or none at all, still leaves a section that says why", async () => {
  assert.match(section(await collectDiagnostics(sources()), "survey"), /^<survey not run>$/);
  const failed = await collectDiagnostics(
    sources({
      networkSurvey: async () => {
        throw new Error("daemon request failed (404)");
      }
    })
  );
  assert.match(section(failed, "survey"), /^<survey unavailable: daemon request failed \(404\)>$/);
});
