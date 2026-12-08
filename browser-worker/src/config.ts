// Configuración del worker. Todo viene de variables de entorno, con valores por defecto seguros.

export interface Config {
  natsURL: string;          // servidor NATS donde escucha el worker
  subject: string;          // asunto de petición/respuesta; debe coincidir con crawler.browser.subject en Go
  concurrency: number;      // páginas renderizadas a la vez
  timeoutMs: number;        // tiempo máximo por página, incluida la espera en la cola
  maxHTMLBytes: number;     // el HTML se trunca a este tamaño
  maxRenders: number;       // después de tantas páginas el navegador se reinicia (evita fugas de memoria)
  userAgent: string;        // se envía en cada página; mismo identificador que el rastreador
  executablePath?: string;  // navegador Chrome/Chromium a usar; si falta, el de Playwright
  proxy?: ProxyConfig;      // proxy explícito; si falta, se ignora el proxy del sistema
  allowPrivate: boolean;    // SOLO para pruebas locales: permite hosts privados y de loopback
}

// ProxyConfig es un proxy con credenciales opcionales. Las credenciales vienen solo del entorno y no se registran.
export interface ProxyConfig {
  server: string;
  username?: string;
  password?: string;
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): Config {
  return {
    natsURL: env.ATLAS_BROWSER_NATS_URL || "nats://127.0.0.1:4222",
    subject: env.ATLAS_BROWSER_SUBJECT || "atlas.browser.render",
    concurrency: intFrom(env.ATLAS_BROWSER_CONCURRENCY, 2, 1, 16),
    timeoutMs: intFrom(env.ATLAS_BROWSER_TIMEOUT_MS, 30_000, 1_000, 120_000),
    maxHTMLBytes: intFrom(env.ATLAS_BROWSER_MAX_HTML_BYTES, 5 * 1024 * 1024, 1024, 50 * 1024 * 1024),
    maxRenders: intFrom(env.ATLAS_BROWSER_MAX_RENDERS, 200, 1, 100_000),
    userAgent: env.ATLAS_BROWSER_USER_AGENT || "AtlasBot/0.1 (+https://github.com/onnasoft/atlas)",
    executablePath: env.ATLAS_BROWSER_EXECUTABLE || undefined,
    proxy: env.ATLAS_BROWSER_PROXY
      ? {
          server: env.ATLAS_BROWSER_PROXY,
          username: env.ATLAS_BROWSER_PROXY_USER || undefined,
          password: env.ATLAS_BROWSER_PROXY_PASS || undefined,
        }
      : undefined,
    allowPrivate: env.ATLAS_BROWSER_ALLOW_PRIVATE === "1",
  };
}

function intFrom(raw: string | undefined, def: number, min: number, max: number): number {
  if (raw === undefined || raw === "") return def;
  const n = Number(raw);
  if (!Number.isInteger(n) || n < min || n > max) {
    throw new Error(`valor inválido ${JSON.stringify(raw)}: debe ser un entero entre ${min} y ${max}`);
  }
  return n;
}
