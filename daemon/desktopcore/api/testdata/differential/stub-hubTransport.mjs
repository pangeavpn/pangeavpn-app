// hubTransport.ts with fetchViaConnectProxy answered by the fake network.
import { sealedCall } from "./harness.mjs";

export * from "../../../../../apps/desktop/src/main/hubTransport.ts";

export async function fetchViaConnectProxy(proxyPort, ip, hostname, requestPath, options = {}) {
  if (options.signal?.aborted) throw new Error("Request aborted");
  const reply = sealedCall(
    "proxy",
    String(proxyPort),
    { method: options.method ?? "GET", path: requestPath, headers: options.headers ?? {}, body: options.body },
    {
      ip,
      hostname,
      timeoutMs: options.timeoutMs ?? null,
      proxyUsername: options.proxyUsername ?? null,
      proxyPassword: options.proxyPassword ?? null
    }
  );
  return new Response(reply.text, { status: reply.status });
}
