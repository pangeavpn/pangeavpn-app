import { test } from "node:test";
import assert from "node:assert/strict";
import { buildWSSProfile, type WSSServerInfo } from "./wssProfile.ts";

const node: WSSServerInfo = {
  remoteHost: "198.51.100.20",
  remotePort: 8443,
  serverName: "fra1.node.example",
  path: "/ws",
  uuid: "vmess-uuid"
};

test("wss dials the node's address with its own hostname as SNI", () => {
  assert.deepEqual(buildWSSProfile(node), {
    localPort: 0,
    remoteHost: "198.51.100.20",
    remotePort: 8443,
    uuid: "vmess-uuid",
    serverName: "fra1.node.example",
    path: "/ws"
  });
});

test("wss defaults to port 443 when the hub names none", () => {
  assert.equal(buildWSSProfile({ ...node, remotePort: undefined })?.remotePort, 443);
});

test("wss is absent when remoteHost is a hostname, never resolved", () => {
  assert.equal(buildWSSProfile({ ...node, remoteHost: "fra1.node.example" }), undefined);
  assert.equal(buildWSSProfile({ ...node, remoteHost: "" }), undefined);
});

test("an IPv6 literal remoteHost is dialled as given", () => {
  assert.equal(buildWSSProfile({ ...node, remoteHost: "2001:db8::20" })?.remoteHost, "2001:db8::20");
});

test("wss is absent when serverName is an address or missing", () => {
  assert.equal(buildWSSProfile({ ...node, serverName: "198.51.100.20" }), undefined);
  assert.equal(buildWSSProfile({ ...node, serverName: "2001:db8::20" }), undefined);
  assert.equal(buildWSSProfile({ ...node, serverName: "  " }), undefined);
});

test("wss is absent without a uuid", () => {
  assert.equal(buildWSSProfile({ ...node, uuid: "" }), undefined);
  assert.equal(buildWSSProfile({ ...node, uuid: undefined as unknown as string }), undefined);
});

test("wss is absent without a block", () => {
  assert.equal(buildWSSProfile(undefined), undefined);
  assert.equal(buildWSSProfile(null), undefined);
});

test("an empty path becomes the root", () => {
  assert.equal(buildWSSProfile({ ...node, path: "  " })?.path, "/");
});

test("userAgent passes through verbatim", () => {
  assert.equal(buildWSSProfile({ ...node, userAgent: "chrome" })?.userAgent, "chrome");
  assert.equal(buildWSSProfile({ ...node, userAgent: "Mozilla/5.0 (X11)" })?.userAgent, "Mozilla/5.0 (X11)");
});

test("an absent or empty userAgent is omitted, not sent blank", () => {
  assert.equal("userAgent" in (buildWSSProfile(node) ?? {}), false);
  assert.equal("userAgent" in (buildWSSProfile({ ...node, userAgent: "" }) ?? {}), false);
});
