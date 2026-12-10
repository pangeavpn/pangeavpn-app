import assert from "node:assert/strict";
import test from "node:test";
import { describeHubProbePath } from "./hubProbePath.ts";

test("every rung names its hub method and what it dialled", () => {
  assert.equal(describeHubProbePath({ kind: "ip", ip: "203.0.113.5" }), "method=directIp host=203.0.113.5");
  assert.equal(
    describeHubProbePath({ kind: "proxy", method: "reality", node: "198.51.100.7", port: 40123 }),
    "method=reality host=198.51.100.7"
  );
  assert.equal(
    describeHubProbePath({ kind: "proxy", method: "shadowsocks", node: "198.51.100.8", port: 40124 }),
    "method=shadowsocks host=198.51.100.8"
  );
  assert.equal(
    describeHubProbePath({ kind: "fronted", host: "relay.example.workers.dev" }),
    "method=fronted host=relay.example.workers.dev"
  );
  assert.equal(describeHubProbePath({ kind: "domain", host: "hub.example" }), "method=normal host=hub.example");
});

test("a proxy path without its node still names the method", () => {
  assert.equal(describeHubProbePath({ kind: "proxy", method: "reality", port: 40123 }), "method=reality");
});

test("the proxy's port and credentials stay out of the line", () => {
  const label = describeHubProbePath({
    kind: "proxy",
    method: "shadowsocks",
    node: "198.51.100.8",
    port: 40124,
    username: "proxy-user",
    password: "proxy-secret"
  });
  for (const leaked of ["40124", "proxy-user", "proxy-secret"]) {
    assert.equal(label.includes(leaked), false, leaked);
  }
});
