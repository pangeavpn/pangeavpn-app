// Go-backed stand-in for src/shared/shadowsocksProfile.ts
// (daemon/internal/clientkit/profile/shadowsocks.go).
import { goPure } from "../../goBridge.ts";
import type { ShadowsocksProfileBlock, ShadowsocksServerInfo } from "../../../src/shared/shadowsocksProfile.ts";

export type { ShadowsocksProfileBlock, ShadowsocksServerInfo };

export function isShadowsocksServerInfo(value: unknown): value is ShadowsocksServerInfo {
  return goPure("shared/shadowsocksProfile.isShadowsocksServerInfo", value);
}

export function buildShadowsocksProfile(shadowsocks: ShadowsocksServerInfo, nodeIp: string): ShadowsocksProfileBlock {
  return goPure("shared/shadowsocksProfile.buildShadowsocksProfile", shadowsocks, nodeIp);
}
