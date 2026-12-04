// Go-backed stand-in for src/main/hubTransport.ts (daemon/desktopcore/hub/transport.go).
//
// The whole exchange (CONNECT, TLS and its verification, the HTTP request
// and response) runs in Go. The adapter only turns Go's status, headers and
// UTF-8 body into the fetch Response the TS resolved with, and forwards the
// AbortSignal (plus whether it had already fired, which a cancel message
// could not race ahead of).
import type { ConnectProxyOptions } from "../../../src/main/hubTransport.ts";
import { GoCallError, goCall, goPure } from "../../goBridge.ts";

export type { ConnectProxyOptions } from "../../../src/main/hubTransport.ts";

const constants = goPure<{ DOH_TLS_OPTIONS: { servername: ""; rejectUnauthorized: false } }>("main/hubTransport.constants");

export const DOH_TLS_OPTIONS = constants.DOH_TLS_OPTIONS;

export function parseConnectStatus(head: string): number {
  try {
    return goPure("main/hubTransport.parseConnectStatus", head);
  } catch (error) {
    throw error instanceof GoCallError ? new Error(error.message) : error;
  }
}

export async function fetchViaConnectProxy(
  proxyPort: number,
  ip: string,
  hostname: string,
  requestPath: string,
  options: ConnectProxyOptions = {}
): Promise<Response> {
  let reply: { status: number; headers: [string, string][]; body: string };
  try {
    reply = await goCall(
      "main/hubTransport.fetchViaConnectProxy",
      {
        proxyPort,
        ip,
        hostname,
        requestPath,
        method: options.method,
        headers: Object.entries(options.headers ?? {}),
        body: options.body,
        timeoutMs: options.timeoutMs,
        ca: options.ca,
        proxyUsername: options.proxyUsername,
        proxyPassword: options.proxyPassword,
        aborted: options.signal?.aborted ?? false
      },
      options.signal
    );
  } catch (error) {
    throw error instanceof GoCallError ? new Error(error.message) : error;
  }
  const headers = new Headers();
  for (const [key, value] of reply.headers) headers.set(key, value);
  return new Response(reply.body, { status: reply.status, headers });
}
