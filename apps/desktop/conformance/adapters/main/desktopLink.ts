// Go-backed stand-in for src/main/desktopLink.ts (daemon/desktopcore/app/desktoplink.go).
//
// Bytes cross as base64. A keypair crosses as its raw private and public
// keys: Go makes or rebuilds it, and this side wraps the raw private key in
// the KeyObject the API exposes. Opening a seal sends the key object's own
// raw keys back, read from the KeyObject (its JWK "d") and from publicKey.
import { createPrivateKey, type KeyObject } from "node:crypto";
import { GoCallError, goPure } from "../../goBridge.ts";

const constants = goPure<{ DESKTOP_LINK_ORIGIN: string; DESKTOP_LINK_PATH: string; DESKTOP_LINK_REDEEM_ROUTE: string }>(
  "main/desktopLink.constants"
);

export const DESKTOP_LINK_ORIGIN = constants.DESKTOP_LINK_ORIGIN;
export const DESKTOP_LINK_PATH = constants.DESKTOP_LINK_PATH;
export const DESKTOP_LINK_REDEEM_ROUTE = constants.DESKTOP_LINK_REDEEM_ROUTE;

// PKCS8 DER header for a raw 32-byte X25519 private key.
const X25519_PKCS8_PREFIX = Buffer.from("302e020100300506032b656e04220420", "hex");

export interface DesktopLinkKeys {
  privateKey: KeyObject;
  /** Raw 32-byte X25519 public key. */
  publicKey: Buffer;
  /** `publicKey` as unpadded base64url: the `k` URL parameter. */
  k: string;
}

export class DesktopLinkCodeError extends Error {
  constructor(message = "browser sign-in code was not accepted") {
    super(message);
    this.name = "DesktopLinkCodeError";
  }
}

export class DesktopLinkSealError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "DesktopLinkSealError";
  }
}

function call<T>(fn: string, ...args: unknown[]): T {
  try {
    return goPure<T>(`main/desktopLink.${fn}`, ...args);
  } catch (error) {
    if (error instanceof GoCallError) {
      if (error.goError.kind === "DesktopLinkSealError") throw new DesktopLinkSealError(error.goError.message);
      throw new Error(error.goError.message);
    }
    throw error;
  }
}

type KeysWire = { privateKey: string; publicKey: string; k: string };

function keysFromWire(w: KeysWire): DesktopLinkKeys {
  const der = Buffer.concat([X25519_PKCS8_PREFIX, Buffer.from(w.privateKey, "base64")]);
  return {
    privateKey: createPrivateKey({ key: der, format: "der", type: "pkcs8" }),
    publicKey: Buffer.from(w.publicKey, "base64"),
    k: w.k
  };
}

function keysToWire(keys: DesktopLinkKeys): { privateKey: string; publicKey: string } {
  const d = String(keys.privateKey.export({ format: "jwk" }).d);
  return { privateKey: Buffer.from(d, "base64url").toString("base64"), publicKey: Buffer.from(keys.publicKey).toString("base64") };
}

export function generateDesktopLinkKeys(): DesktopLinkKeys {
  return keysFromWire(call("generateDesktopLinkKeys"));
}

export function desktopLinkKeysFromRaw(rawPrivateKey: Buffer): DesktopLinkKeys {
  return keysFromWire(call("desktopLinkKeysFromRaw", Buffer.from(rawPrivateKey).toString("base64")));
}

export function newDesktopLinkState(): string {
  return call("newDesktopLinkState");
}

export function buildDesktopLinkUrl(k: string, state: string, port: number): string {
  return call("buildDesktopLinkUrl", k, state, String(port));
}

export function desktopLinkPairingCode(publicKey: Buffer): string {
  return call("desktopLinkPairingCode", Buffer.from(publicKey).toString("base64"));
}

export function normalizeDesktopLinkCode(input: unknown): string | null {
  return call("normalizeDesktopLinkCode", input);
}

export function formatDesktopLinkCodeInput(input: string): string {
  return call("formatDesktopLinkCodeInput", input);
}

export function openDesktopLinkSeal(sealed: unknown, keys: DesktopLinkKeys): string {
  return call("openDesktopLinkSeal", sealed, keysToWire(keys));
}

export function openDesktopLinkNamesWrap(sealed: unknown, keys: DesktopLinkKeys): Buffer {
  return Buffer.from(call<string>("openDesktopLinkNamesWrap", sealed, keysToWire(keys)), "base64");
}
