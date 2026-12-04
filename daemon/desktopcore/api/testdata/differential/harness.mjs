// The fake network both implementations of the hub client run against. The
// recorder (record.mjs) plays it for the TS pangeaApiClient; the Go replay
// (../../differential_test.go) plays the same rules for desktopcore/api.
// Every request is logged with the inner request it carried, decrypted.
import crypto from "node:crypto";
import { deriveV2Keys, v2AssociatedData } from "../../../../../apps/desktop/src/main/secureChannel.ts";

// The test hub's X25519 key, and the fixed KEM encapsulation the fake daemon
// hands out: the hub reads both, so it can open every envelope.
export const SERVER_PRIVATE_RAW = Buffer.alloc(32, 0x42);
export const KEM_CIPHERTEXT = Buffer.alloc(1088, 0x07).toString("base64");
export const KEM_SHARED_SECRET = Buffer.alloc(32, 0x09).toString("base64");
// The one key pair crypto.generateKeyPairSync("x25519") returns in a run:
// the WireGuard key and every ephemeral key.
export const FIXED_PRIVATE_RAW = Buffer.alloc(32, 0x11);

const PKCS8_X25519 = Buffer.from("302e020100300506032b656e04220420", "hex");
const SPKI_X25519 = Buffer.from("302a300506032b656e032100", "hex");

export function x25519Private(raw) {
  return crypto.createPrivateKey({ key: Buffer.concat([PKCS8_X25519, raw]), format: "der", type: "pkcs8" });
}
export const serverPrivateKey = x25519Private(SERVER_PRIVATE_RAW);
export const serverPublicKey = crypto.createPublicKey(serverPrivateKey);

export const state = {
  now: 0,
  events: [],
  rules: [],
  network: {},
  counters: new Map()
};

export function reset(scenario) {
  state.now = scenario.now ?? 1_700_000_000_000;
  state.events = [];
  state.rules = scenario.rules ?? [];
  state.networks = scenario.networks ?? {};
  state.network = state.networks[scenario.network ?? "home"] ?? {};
  state.counters = new Map();
}

export function record(event) {
  state.events.push(event);
}

/**
 * The first rule for this call, and its next reply (the last one repeats).
 * A rule's route matches the inner route without its query string.
 */
export function nextReply(kind, target, route, probe) {
  const routePath = route === undefined ? undefined : route.split("?")[0];
  for (const [index, rule] of state.rules.entries()) {
    if (rule.kind !== kind) continue;
    if (rule.target !== undefined && rule.target !== target) continue;
    if (rule.route !== undefined && rule.route !== routePath) continue;
    if (rule.probe !== undefined && rule.probe !== probe) continue;
    const used = state.counters.get(index) ?? 0;
    state.counters.set(index, used + 1);
    const replies = rule.replies ?? [rule.reply ?? {}];
    return replies[Math.min(used, replies.length - 1)];
  }
  return undefined;
}

function openEnvelope(text) {
  const env = JSON.parse(text);
  const eph = crypto.createPublicKey({
    key: Buffer.concat([SPKI_X25519, Buffer.from(env.eph, "base64")]),
    format: "der",
    type: "spki"
  });
  const dh = crypto.diffieHellman({ privateKey: serverPrivateKey, publicKey: eph });
  const keys = deriveV2Keys(dh, Buffer.from(KEM_SHARED_SECRET, "base64"));
  const aad = v2AssociatedData(env.eph, env.kem);
  const d = crypto.createDecipheriv("aes-256-gcm", keys.c2s, Buffer.from(env.iv, "base64"));
  d.setAAD(aad);
  d.setAuthTag(Buffer.from(env.tag, "base64"));
  const plain = Buffer.concat([d.update(Buffer.from(env.ct, "base64")), d.final()]).toString("utf8");
  return { plain, s2c: keys.s2c, aad, kem: env.kem };
}

function seal(key, aad, plaintext) {
  const iv = Buffer.alloc(12, 0x05);
  const c = crypto.createCipheriv("aes-256-gcm", key, iv);
  c.setAAD(aad);
  const ct = Buffer.concat([c.update(plaintext, "utf8"), c.final()]);
  return JSON.stringify({ iv: iv.toString("base64"), ct: ct.toString("base64"), tag: c.getAuthTag().toString("base64") });
}

/** The inner request as sent, without its send time. */
function innerWithoutTs(plain) {
  const inner = JSON.parse(plain);
  delete inner.ts;
  return inner;
}

/**
 * One sealed request on the wire. Returns { status, text } or throws the
 * reply's error. `extra` is logged alongside (proxy port, timeouts).
 */
export function sealedCall(kind, target, outer, extra = {}) {
  const opened = openEnvelope(outer.body);
  const inner = innerWithoutTs(opened.plain);
  const probe = !Object.keys(inner.headers ?? {}).includes("X-Pangea-App");
  record({ net: kind, target, method: outer.method, path: outer.path, headers: outer.headers, inner: JSON.stringify(inner), ...extra });
  const reply = nextReply(kind, target, inner.route, probe);
  if (!reply) throw new Error(`connect ECONNREFUSED ${target}`);
  if (reply.error) throw new Error(reply.error);
  if (reply.outerStatus !== undefined) return { status: reply.outerStatus, text: reply.text ?? "" };
  if (reply.html) return { status: 200, text: "\n  <html><body>blocked</body></html>" };
  if (reply.garbage) return { status: 200, text: '{"iv":"AAAAAAAAAAAAAAAA","ct":"","tag":"AAAAAAAAAAAAAAAAAAAAAA=="}' };
  const innerReply = reply.innerRaw !== undefined ? reply.innerRaw : { status: reply.status ?? 200, body: reply.body };
  return { status: 200, text: seal(opened.s2c, opened.aad, JSON.stringify(innerReply)) };
}

/** A plain call to a fake collaborator: the daemon, its proxies, the dead drop. */
export function plainCall(kind, target, args) {
  record({ call: kind, target, args: JSON.stringify(args ?? null) });
  const reply = nextReply(kind, target, undefined, undefined);
  if (reply?.error) throw new Error(reply.error);
  return reply;
}
