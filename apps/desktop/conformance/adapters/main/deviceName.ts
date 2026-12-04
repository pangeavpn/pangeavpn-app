// Go-backed stand-in for src/main/deviceName.ts (daemon/desktopcore/app/devicename.go).
//
// Buffers cross as base64. Hub lists and rows cross as JSON text, so Go
// keeps their key order and unknown fields, as the TS did with the objects.
// renameDevice runs in Go, and the caller's HubCall is called back here
// (runWithCallbacks), so a failure it throws comes back as the same object.
import type { DeviceRow, HubCall, HubDeviceList, HubDeviceRow, SealedRename } from "../../../src/main/deviceName.ts";
import { GoCallError, goPure, toWire } from "../../goBridge.ts";
import { jsErrorFromGo, runWithCallbacks } from "./diagnosticsReport.ts";

export type { DeviceRow, HubCall, HubDeviceList, HubDeviceRow, SealedRename } from "../../../src/main/deviceName.ts";

function call<T>(fn: string, ...args: unknown[]): T {
  try {
    return goPure<T>(`main/deviceName.${fn}`, ...args);
  } catch (error) {
    throw error instanceof GoCallError ? jsErrorFromGo(error.goError) : error;
  }
}

const b64 = (buf: Buffer | null | undefined): string | null => (buf == null ? null : Buffer.from(buf).toString("base64"));
const buf = (text: string | null): Buffer | null => (text === null ? null : Buffer.from(text, "base64"));
const json = (value: unknown): string => JSON.stringify(toWire(value));

const constants = call<{
  NAME_MAX: number;
  RENAME_NEEDS_ACCOUNT_NUMBER: string;
  NAME_KEY_UNREADABLE: string;
  RENAME_NEEDS_NAMES_KEY: string;
}>("constants");

export const NAME_MAX = constants.NAME_MAX;
export const RENAME_NEEDS_ACCOUNT_NUMBER = constants.RENAME_NEEDS_ACCOUNT_NUMBER;
export const NAME_KEY_UNREADABLE = constants.NAME_KEY_UNREADABLE;
export const RENAME_NEEDS_NAMES_KEY = constants.RENAME_NEEDS_NAMES_KEY;

export function normalizeAccountNumber(raw: string): string {
  return call("normalizeAccountNumber", raw);
}

export function numberWrapKey(credential: string | null): Buffer | null {
  return buf(call("numberWrapKey", credential));
}

export function isAppToken(credential: string | null | undefined): boolean {
  return call("isAppToken", credential);
}

export function wrapKeyFor(credential: string | null, namesWrap?: Buffer | null): Buffer | null {
  const out = call<{ key: string; namesWrap: boolean } | null>("wrapKeyFor", credential, b64(namesWrap));
  if (out === null) return null;
  // The TS returns the caller's own namesWrap Buffer for an app token.
  return out.namesWrap ? namesWrap! : buf(out.key);
}

export const newNameKey = (): Buffer => buf(call("newNameKey"))!;

export function sealValue(prefix: string, key: Buffer, plain: Buffer, aad: string, nonce?: Buffer): string {
  return call("sealValue", prefix, b64(key), b64(plain), aad, nonce === undefined ? undefined : b64(nonce));
}

export function openValue(prefix: string, key: Buffer | null, stored: unknown, aad: string): Buffer | null {
  return buf(call("openValue", prefix, b64(key), stored, aad));
}

export const wrapNameKey = (wrapKey: Buffer, k: Buffer, nonce?: Buffer): string =>
  call("wrapNameKey", b64(wrapKey), b64(k), nonce === undefined ? undefined : b64(nonce));

export function unwrapNameKey(wrapKey: Buffer | null, wrapped: unknown): Buffer | null {
  return buf(call("unwrapNameKey", b64(wrapKey), wrapped));
}

export const sealName = (k: Buffer, deviceId: string, name: string, nonce?: Buffer): string =>
  call("sealName", b64(k), deviceId, name, nonce === undefined ? undefined : b64(nonce));

export function openName(k: Buffer | null, deviceId: string, sealed: unknown): string | null {
  return call("openName", b64(k), deviceId, sealed);
}

export function checkDeviceName(raw: unknown): string {
  return call("checkDeviceName", raw);
}

export function displayName(row: HubDeviceRow, k: Buffer | null): string {
  return call("displayName", json(row), b64(k));
}

export function shownDevices(list: HubDeviceList, credential: string | null, namesWrap?: Buffer | null): DeviceRow[] {
  return call("shownDevices", json(list), credential, b64(namesWrap));
}

export function sealRename(
  list: HubDeviceList,
  credential: string | null,
  deviceId: string,
  name: string,
  namesWrap?: Buffer | null
): SealedRename {
  return call("sealRename", json(list), credential, deviceId, name, b64(namesWrap));
}

export async function renameDevice(
  hubCall: HubCall,
  credential: string | null,
  deviceId: string,
  name: unknown,
  namesWrap?: Buffer | null
): Promise<void> {
  await runWithCallbacks<null>(
    "main/deviceName.renameDevice",
    { credential, deviceId, name: toWire(name), namesWrap: b64(namesWrap) },
    {
      call: (args: { method: string; route: string; hasBody: boolean; body?: unknown }) =>
        args.hasBody ? hubCall(args.method, args.route, args.body) : hubCall(args.method, args.route)
    }
  );
}
