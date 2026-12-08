// Contract between the Go core and the worker. NATS request/reply, in JSON.
//
//   request:   {"url": "https://example.org/page"}
//   respuesta: {"ok": true,  "url": "...", "status": 200, "html": "...", "truncated": false}
//              {"ok": false, "code": "blocked", "error": "..."}
import type { Rendered, FailureCode } from "./render.ts";

export type Reply =
  | ({ ok: true } & Rendered)
  | { ok: false; code: FailureCode | "invalid_request"; error: string };

export function parseRequest(data: Uint8Array): { url: string } | null {
  try {
    const body = JSON.parse(new TextDecoder().decode(data)) as { url?: unknown };
    return typeof body.url === "string" ? { url: body.url } : null;
  } catch {
    return null;
  }
}

export function encodeReply(reply: Reply): Uint8Array {
  return new TextEncoder().encode(JSON.stringify(reply));
}
