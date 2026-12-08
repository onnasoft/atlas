// Contrato entre el núcleo Go y el worker. Petición/respuesta de NATS, en JSON.
//
//   petición:  {"url": "https://ejemplo.org/pagina"}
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
