import { test } from "node:test";
import assert from "node:assert/strict";
import type { ServerInfo } from "./ipc.ts";
import {
  CDN_CONTROL_NAME,
  SURVEY_MAX_TARGETS,
  dialledServerId,
  formatSurvey,
  planSurvey,
  serverSurveyTargets
} from "./surveyTargets.ts";

function server(id: string, extra: Partial<ServerInfo> = {}): ServerInfo {
  return {
    id,
    name: id,
    region: id,
    country: "AU",
    cloak: { remoteHost: "198.51.100.9", uid: "u", publicKey: "k" },
    ...extra
  } as ServerInfo;
}

const wss = {
  remoteHost: "198.51.100.20",
  remotePort: 8443,
  serverName: "syd1.node.example",
  path: "/secret",
  uuid: "v",
  altServerNames: ["host-1.provider.example", "SYD1.node.example", "not a name", "host-1.provider.example"]
};
const cdn = {
  remoteHost: "edge.cdn.example",
  remoteIp: "203.0.113.5",
  uuid: "vless",
  path: "/vl",
  serverName: "sync.cdn.example",
  vmess: { uuid: "vmess", path: "/vm" }
};

test("a server's survey asks about each name its routes dial, the way they dial it", () => {
  assert.deepEqual(serverSurveyTargets(server("au-sydney-1", { wss, cdn } as Partial<ServerInfo>)), [
    { label: "wss", serverName: "syd1.node.example", dial: "198.51.100.20", port: 8443, path: "/secret", websocket: true },
    { label: "wss-alt1", serverName: "host-1.provider.example", dial: "198.51.100.20", port: 8443, path: "/secret", websocket: true },
    { label: "cdn", dial: "203.0.113.5", port: 443, serverName: "sync.cdn.example", path: "/vl" },
    { label: "cdnws", dial: "203.0.113.5", port: 443, serverName: "sync.cdn.example", path: "/vm", websocket: true },
    { label: "cdn-control", dial: "203.0.113.5", port: 443, serverName: CDN_CONTROL_NAME, websocket: true }
  ]);
});

test("a wss block the profile would drop is not surveyed either", () => {
  const targets = serverSurveyTargets(server("x", { wss: { ...wss, remoteHost: "syd1.node.example" } } as Partial<ServerInfo>));
  assert.deepEqual(targets, []);
});

test("the dialled server is a hop's entry, a single hop's own server otherwise", () => {
  assert.equal(dialledServerId("auto-eu-london-1"), "eu-london-1");
  assert.equal(dialledServerId("auto-eu-london-1-via-au-sydney-1"), "au-sydney-1");
  assert.equal(dialledServerId("manual"), null);
  assert.equal(dialledServerId(null), null);
});

test("the plan takes the last server, then a direct one when it has none, with one CDN control", () => {
  const servers = [
    server("eu-london-1", { cdn } as Partial<ServerInfo>),
    server("au-sydney-1", { wss, cdn } as Partial<ServerInfo>),
    server("us-east-1", { wss } as Partial<ServerInfo>)
  ];
  const plan = planSurvey(servers, "auto-eu-london-1");
  assert.deepEqual(plan.map((group) => group.serverId), ["eu-london-1", "au-sydney-1"]);
  const labels = plan.flatMap((group) => group.targets.map((target) => target.label));
  assert.equal(labels.filter((label) => label === "cdn-control").length, 1);
  assert.deepEqual(planSurvey(servers, "auto-au-sydney-1").map((group) => group.serverId), ["au-sydney-1"]);
  assert.deepEqual(planSurvey(servers, null).map((group) => group.serverId), ["au-sydney-1"]);
  assert.deepEqual(planSurvey([], null), []);
});

test("the plan stays within what the daemon accepts", () => {
  const many = { ...wss, altServerNames: ["a.example", "b.example", "c.example", "d.example"] };
  const servers = Array.from({ length: 6 }, (_, i) => server(`n${i}`, { wss: many, cdn } as Partial<ServerInfo>));
  const plan = planSurvey(servers, "auto-n0");
  assert.ok(plan.flatMap((group) => group.targets).length <= SURVEY_MAX_TARGETS);
});

test("the section groups the daemon's lines under each server, in order", () => {
  const plan = planSurvey([server("au-sydney-1", { wss } as Partial<ServerInfo>)], "auto-au-sydney-1");
  const text = formatSurvey(plan, ["wss line", "alt line"], new Date("2026-12-02T23:00:00Z"));
  assert.equal(
    text,
    "survey at 2026-12-02T23:00:00.000Z, asked by the daemon from outside any tunnel\nau-sydney-1:\n  wss line\n  alt line"
  );
});
