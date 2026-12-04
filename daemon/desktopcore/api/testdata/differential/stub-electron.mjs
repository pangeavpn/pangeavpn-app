// electron, as pangeaApiClient.ts uses it: app.getVersion and net.fetch.
import { sealedCall } from "./harness.mjs";

export const app = { getVersion: () => "9.9.9" };

export const net = {
  async fetch(url, init = {}) {
    if (init.signal?.aborted) throw new DOMException("This operation was aborted", "AbortError");
    const parsed = new URL(url);
    const reply = sealedCall("net", parsed.host, {
      method: init.method ?? "GET",
      path: parsed.pathname + parsed.search,
      headers: init.headers ?? {},
      body: init.body
    });
    return new Response(reply.text, { status: reply.status });
  }
};

export default { app, net };
