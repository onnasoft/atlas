// Política de red: qué URLs puede abrir el navegador. El contenido de las páginas no es confiable,
// y el navegador ejecuta su JavaScript, así que no debe poder llegar a la red interna.
import { lookup } from "node:dns/promises";
import { isIP } from "node:net";

export type Verdict = { ok: true; url: URL } | { ok: false; code: "invalid_url"; reason: string };

// checkURL valida la forma de la URL, sin tocar la red.
export function checkURL(raw: string): Verdict {
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return { ok: false, code: "invalid_url", reason: "URL no válida" };
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    return { ok: false, code: "invalid_url", reason: "solo se admiten http y https" };
  }
  if (url.username || url.password) {
    return { ok: false, code: "invalid_url", reason: "la URL no puede llevar credenciales" };
  }
  if (!url.hostname) {
    return { ok: false, code: "invalid_url", reason: "la URL no tiene host" };
  }
  return { ok: true, url };
}

// hostAllowed decide si el navegador puede conectarse a host. Resuelve el nombre y exige que todas las
// direcciones sean públicas: un dominio público que apunta a una IP privada también se bloquea.
export async function hostAllowed(host: string, allowPrivate: boolean): Promise<boolean> {
  if (allowPrivate) return true;
  const bare = host.replace(/^\[|\]$/g, "");
  if (isIP(bare)) return isPublicIP(bare);
  try {
    const addresses = await lookup(bare, { all: true, verbatim: true });
    return addresses.length > 0 && addresses.every((a) => isPublicIP(a.address));
  } catch {
    return false;
  }
}

// isPublicIP es false para loopback, redes privadas, enlace local, CGNAT, multicast y reservadas.
export function isPublicIP(address: string): boolean {
  const v = isIP(address);
  if (v === 4) return isPublicV4(address);
  if (v === 6) {
    const lower = address.toLowerCase();
    const mapped = lower.match(/^::ffff:(\d+\.\d+\.\d+\.\d+)$/);
    if (mapped) return isPublicV4(mapped[1]);
    if (lower === "::" || lower === "::1") return false;
    if (/^f[cd]/.test(lower)) return false; // fc00::/7 único local
    if (/^fe[89ab]/.test(lower)) return false; // fe80::/10 enlace local
    if (lower.startsWith("ff")) return false; // multicast
    if (lower.startsWith("2001:db8")) return false; // documentación
    return true;
  }
  return false;
}

function isPublicV4(address: string): boolean {
  const [a, b] = address.split(".").map(Number);
  if (a === 0 || a === 10 || a === 127) return false;
  if (a === 169 && b === 254) return false;
  if (a === 172 && b >= 16 && b <= 31) return false;
  if (a === 192 && b === 168) return false;
  if (a === 192 && b === 0) return false; // 192.0.0.0/24 y documentación
  if (a === 100 && b >= 64 && b <= 127) return false; // CGNAT
  if (a === 198 && (b === 18 || b === 19)) return false; // pruebas de benchmark
  if (a >= 224) return false; // multicast y reservadas
  return true;
}
