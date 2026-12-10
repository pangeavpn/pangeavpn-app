import { test } from "node:test";
import assert from "node:assert/strict";
import type { ServerInfo } from "./ipc.ts";
import { toPublicServerInfo } from "./publicServerInfo.ts";

const server: ServerInfo = {
  id: "de-fra-1",
  name: "Frankfurt",
  region: "de-fra",
  country: "DE",
  cloak: { remoteHost: "198.51.100.20", uid: "uid", publicKey: "pk" },
  wss: { remoteHost: "198.51.100.20", serverName: "fra1.node.example", path: "/ws", uuid: "vmess-uuid" }
};

test("a dialable wss block is offered", () => {
  assert.equal(toPublicServerInfo(server).wss, true);
});

test("a wss block the profile would drop is not offered", () => {
  const byName = { ...server, wss: { ...server.wss!, remoteHost: "fra1.node.example" } };
  assert.equal(toPublicServerInfo(byName).wss, false);
  assert.equal(toPublicServerInfo({ ...server, wss: undefined }).wss, false);
});

test("no wss credential crosses to the renderer", () => {
  assert.equal(JSON.stringify(toPublicServerInfo(server)).includes("vmess-uuid"), false);
});
