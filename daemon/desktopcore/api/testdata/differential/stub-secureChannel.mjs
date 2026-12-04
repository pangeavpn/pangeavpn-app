// secureChannel.ts with sealRequest sealing to the test hub's key instead of
// the pinned one; everything else is the real module.
import {
  encryptRequestV2,
  SecureChannelUnavailableError,
  SERVER_KEM_PUBLIC_KEY_B64
} from "../../../../../apps/desktop/src/main/secureChannel.ts";
import { PQ_ALGORITHM } from "../../../../../apps/desktop/src/shared/postQuantum.ts";
import { serverPublicKey } from "./harness.mjs";

export * from "../../../../../apps/desktop/src/main/secureChannel.ts";

export async function sealRequest(method, route, headers, body, encapsulate, serverKemPublicKey = SERVER_KEM_PUBLIC_KEY_B64) {
  if (!serverKemPublicKey) throw new SecureChannelUnavailableError("no hub KEM key pinned");
  if (!encapsulate) throw new SecureChannelUnavailableError("no daemon to encapsulate");
  let kem;
  try {
    kem = await encapsulate(PQ_ALGORITHM, serverKemPublicKey);
  } catch (err) {
    throw new SecureChannelUnavailableError(err instanceof Error ? err.message : String(err));
  }
  if (!kem) throw new SecureChannelUnavailableError("daemon has no encapsulate route");
  return encryptRequestV2(method, route, headers, body, kem, serverPublicKey);
}
