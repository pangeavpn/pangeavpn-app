// Records how the TS hub client (apps/desktop/src/main/pangeaApiClient.ts)
// behaves on every scenario in scenarios.mjs: each request it puts on the
// fake network (decrypted), each daemon/proxy/dead-drop call, each hook,
// each log line and each result, in order. The Go port replays the same
// scenarios and must produce the same record (../../differential_test.go).
//
//   node --import ./daemon/desktopcore/api/testdata/differential/register.mjs \
//        daemon/desktopcore/api/testdata/differential/record.mjs
//
// writes fixtures.json beside this file.
import crypto from "node:crypto";
import fs from "node:fs";
import https from "node:https";
import { syncBuiltinESMExports } from "node:module";
import os from "node:os";
import path from "node:path";
import { EventEmitter } from "node:events";
import { fileURLToPath } from "node:url";
import * as harness from "./harness.mjs";
import { scenarios } from "./scenarios.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// Date.now is the scenario's clock; timers stay real.
Date.now = () => harness.state.now;

// One key pair for every x25519 generation, so the WireGuard key is known.
const realGenerate = crypto.generateKeyPairSync;
crypto.generateKeyPairSync = (type, ...rest) => {
  if (type !== "x25519") return realGenerate(type, ...rest);
  const privateKey = harness.x25519Private(harness.FIXED_PRIVATE_RAW);
  return { privateKey, publicKey: crypto.createPublicKey(privateKey) };
};
os.networkInterfaces = () => harness.state.network;

// https.request as fetchDohResolved drives it.
https.request = (options, callback) => {
  const req = new EventEmitter();
  let body = "";
  let destroyed = false;
  req.write = (chunk) => {
    body += chunk;
  };
  req.destroy = () => {
    destroyed = true;
  };
  req.end = () => {
    setImmediate(() => {
      if (destroyed) return;
      let reply;
      try {
        reply = harness.sealedCall("https", options.hostname, {
          method: options.method,
          path: options.path,
          headers: options.headers,
          body
        }, { port: options.port, servername: options.servername ?? null, rejectUnauthorized: options.rejectUnauthorized ?? null });
      } catch (err) {
        req.emit("error", err);
        return;
      }
      const res = new EventEmitter();
      res.statusCode = reply.status;
      res.headers = { "content-type": "application/json" };
      callback(res);
      res.emit("data", Buffer.from(reply.text, "utf8"));
      res.emit("end");
    });
  };
  return req;
};

// The global fetch the DoH lookups use.
globalThis.fetch = async (url, init = {}) => {
  const parsed = new URL(url);
  harness.record({ net: "doh", target: parsed.host, path: parsed.pathname + parsed.search, headers: init.headers ?? {} });
  const reply = harness.nextReply("doh", parsed.host, undefined, undefined);
  if (!reply) throw new TypeError("fetch failed");
  if (reply.error) throw new Error(reply.error);
  return new Response(reply.text ?? JSON.stringify(reply.json ?? {}), { status: reply.status ?? 200 });
};
syncBuiltinESMExports();

const realLog = console.log;
const logLine = (...args) => harness.record({ log: args.map((a) => (typeof a === "string" ? a : String(a))).join(" ") });
console.log = logLine;
console.warn = logLine;

const { PangeaApiClient } = await import("../../../../../apps/desktop/src/main/pangeaApiClient.ts");

function errorRecord(err) {
  const out = { name: err?.name ?? "Error", message: err?.message ?? String(err) };
  if (typeof err?.status === "number") out.status = err.status;
  return out;
}

function valueRecord(value) {
  if (value === undefined) return { undefined: true };
  return { json: JSON.stringify(value) };
}

function wire(client, scenario) {
  const hook = (name) => (value) => harness.record({ hook: name, value: JSON.stringify(value ?? null) });
  client.onHubIp(hook("hubIp"));
  client.onHubStatusChanged(hook("hubStatus"));
  client.onHubShadowsocksResolved(hook("hubShadowsocks"));
  client.onHubRealityResolved(hook("hubReality"));
  client.onHubRoutesChanged(hook("hubRoutes"));
  client.onFrontedEndpointsResolved(hook("frontedEndpoints"));
  client.onDeadDropStateChanged(hook("deadDropState"));
  client.onServersResolved(hook("servers"));
  client.onSubscriptionResolved(hook("subscription"));
  if (scenario.postQuantum !== false) {
    client.setPostQuantum({
      pqOffer: async () => harness.plainCall("pqOffer")?.value ?? null,
      pqFinish: async (id, answer) => harness.plainCall("pqFinish", undefined, { id, answer })?.value,
      pqEncapsulate: async () => {
        const reply = harness.nextReply("encapsulate", undefined, undefined, undefined);
        if (reply?.error) throw new Error(reply.error);
        if (reply && "value" in reply) return reply.value;
        return { kemCiphertext: harness.KEM_CIPHERTEXT, sharedSecret: harness.KEM_SHARED_SECRET };
      }
    });
  }
  for (const [kind, setter] of [
    ["shadowsocks", "setShadowsocksHubProxy"],
    ["reality", "setRealityHubProxy"]
  ]) {
    if (!scenario.proxies?.includes(kind)) continue;
    const prefix = kind === "shadowsocks" ? "ss" : "reality";
    client[setter]({
      start: async (creds) => harness.plainCall(`${prefix}Start`, creds.remoteHost, creds)?.value ?? null,
      stop: async () => {
        harness.plainCall(`${prefix}Stop`);
      }
    });
  }
}

async function runStep(client, step) {
  const [name, ...args] = step;
  switch (name) {
    case "advance":
      harness.state.now += args[0];
      return undefined;
    case "setNetwork":
      harness.state.network = harness.state.networks[args[0]] ?? {};
      return undefined;
    case "setIdentityPubkey":
      client.identityPubkey = args[0];
      return undefined;
    case "setNamesWrapKey":
      return client.setNamesWrapKey(args[0] === null ? null : Buffer.from(args[0], "base64"));
    case "provisionCancelled": {
      const controller = new AbortController();
      controller.abort();
      return client.provision(args[0], controller.signal, args[1] ?? undefined);
    }
    case "provision":
      return client.provision(args[0], undefined, args[1] ?? undefined);
    case "anonymousRequest":
      return client.anonymousRequest(args[0], args[1], args[2], { timeoutMs: args[3] });
    default:
      return client[name](...args);
  }
}

const out = [];
for (const scenario of scenarios) {
  harness.reset(scenario);
  const client = new PangeaApiClient();
  wire(client, scenario);
  for (const [index, step] of (scenario.steps ?? []).entries()) {
    try {
      const value = await runStep(client, step);
      harness.record({ step: index, ...valueRecord(value) });
    } catch (err) {
      harness.record({ step: index, error: errorRecord(err) });
    }
  }
  // Let fire-and-forget work (a proxy stop) land before the record closes.
  await new Promise((resolve) => setTimeout(resolve, 20));
  out.push({ ...scenario, events: harness.state.events });
  realLog(`recorded ${scenario.name}: ${harness.state.events.length} events`);
}

fs.writeFileSync(path.join(here, "fixtures.json"), `${JSON.stringify({ scenarios: out }, null, 1)}\n`);
