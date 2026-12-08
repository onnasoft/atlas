// Worker configuration. Everything comes from environment variables, with safe defaults.

export interface Config {
  natsURL: string;          // NATS server the worker listens on
  subject: string;          // request/reply subject; must match crawler.browser.subject in Go
  concurrency: number;      // pages rendered at the same time
  timeoutMs: number;        // maximum time per page, including the wait in the queue
  maxHTMLBytes: number;     // the HTML is truncated to this size
  maxRenders: number;       // after this many pages the browser restarts (avoids memory leaks)
  userAgent: string;        // sent with every page; same identifier as the crawler
  executablePath?: string;  // Chrome/Chromium browser to use; if missing, Playwright's
  proxy?: ProxyConfig;      // explicit proxy; if missing, the system proxy is ignored
  allowPrivate: boolean;    // FOR LOCAL TESTS ONLY: allows private and loopback hosts
}

// ProxyConfig is a proxy with optional credentials. Credentials come only from the environment and are never logged.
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
    throw new Error(`invalid value ${JSON.stringify(raw)}: must be an integer between ${min} and ${max}`);
  }
  return n;
}
