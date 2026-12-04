// Go-backed stand-in for src/main/secureChannel.ts (daemon/desktopcore/hub/securechannel.go).
//
// Sealing, the key schedule and opening replies all run in Go. Three things
// are only carried across here: the body and headers go over as
// JSON.stringify(body) and Object.entries(headers), which keep the key order
// a decoded JSON object would lose; a KeyObject goes over as its raw key; and
// the test's encapsulator stays in JavaScript, called when Go asks for it.
import type { KeyObject } from "node:crypto";

import type { Encapsulation } from "../../../src/shared/postQuantum.ts";
import {
  SecureChannelUnavailableError,
  type EncryptedResponse,
  type Encapsulator,
  type InnerResponse,
  type SealedRequest
} from "../../../src/main/secureChannel.ts";
import { GoCallError, goCall, goPure } from "../../goBridge.ts";

export * from "../../../src/main/secureChannel.ts";

const X25519_SPKI_PREFIX_LENGTH = 12;

const constants = goPure<{ SERVER_KEM_PUBLIC_KEY_B64: string }>("main/secureChannel.constants");

export const SERVER_KEM_PUBLIC_KEY_B64 = constants.SERVER_KEM_PUBLIC_KEY_B64;

interface GoSealed {
  route: "/v2/secure";
  envelope: SealedRequest["envelope"];
  opener: { s2c: string; aad: string };
}

type Step = { done: GoSealed } | { bridgeId: string; call: { name: string; args: { algorithm: string; kemPublicKey: string } } };

function rethrow(error: unknown): never {
  if (!(error instanceof GoCallError)) throw error;
  if (error.goError.kind === "secure_channel_unavailable") {
    throw new SecureChannelUnavailableError(String(error.goError.fields?.detail ?? ""));
  }
  throw new Error(error.message);
}

function pure<T>(fn: string, ...args: unknown[]): T {
  try {
    return goPure<T>(`main/secureChannel.${fn}`, ...args);
  } catch (error) {
    rethrow(error);
  }
}

function bodyJson(body: unknown): string | undefined {
  return JSON.stringify(body) as string | undefined;
}

function asSealed(sealed: GoSealed): SealedRequest {
  return {
    route: sealed.route,
    envelope: sealed.envelope,
    open: (encrypted: EncryptedResponse) => pure<InnerResponse>("openReply", sealed.opener, encrypted)
  };
}

export function deriveV2Keys(dhSecret: Buffer, kemSecret: Buffer): { c2s: Buffer; s2c: Buffer } {
  const keys = pure<{ c2s: string; s2c: string }>("deriveV2Keys", dhSecret.toString("base64"), kemSecret.toString("base64"));
  return { c2s: Buffer.from(keys.c2s, "base64"), s2c: Buffer.from(keys.s2c, "base64") };
}

export function v2AssociatedData(ephB64: string, kemB64: string): Buffer {
  return Buffer.from(pure<string>("v2AssociatedData", ephB64, kemB64), "base64");
}

export function encryptRequestV2(
  method: string,
  route: string,
  headers: Record<string, string>,
  body: unknown,
  kem: Encapsulation,
  serverKey?: KeyObject
): SealedRequest {
  const rawKey = serverKey
    ? (serverKey.export({ type: "spki", format: "der" }) as Buffer).subarray(X25519_SPKI_PREFIX_LENGTH).toString("base64")
    : undefined;
  return asSealed(pure<GoSealed>("encryptRequestV2", method, route, Object.entries(headers), bodyJson(body), kem, rawKey));
}

export async function sealRequest(
  method: string,
  route: string,
  headers: Record<string, string>,
  body: unknown,
  encapsulate: Encapsulator | null,
  serverKemPublicKey?: string
): Promise<SealedRequest> {
  try {
    let step = await goCall<Step>("main/secureChannel.sealRequest", {
      method,
      route,
      headers: Object.entries(headers),
      body: bodyJson(body),
      hasEncapsulator: Boolean(encapsulate),
      serverKemPublicKey
    });
    while (!("done" in step)) {
      let outcome: { result: Encapsulation | null } | { error: string };
      try {
        const result = await (encapsulate as Encapsulator)(step.call.args.algorithm, step.call.args.kemPublicKey);
        outcome = { result: result ?? null };
      } catch (err) {
        outcome = { error: err instanceof Error ? err.message : String(err) };
      }
      step = await goCall<Step>("main/secureChannel.resume", { bridgeId: step.bridgeId, outcome });
    }
    return asSealed(step.done);
  } catch (error) {
    rethrow(error);
  }
}
