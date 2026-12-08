// Renders a page with Chromium: runs its JavaScript and returns the resulting HTML.
//
// Guarantees:
//   - Only public http/https URLs: every network request of the page (including redirects and
//     resources) goes through the network policy; anything that does not comply is aborted.
//   - Maximum time per page, counting the wait in the queue.
//   - Maximum number of pages in parallel.
//   - The browser restarts after maxRenders pages, without cutting off the ones still open.
import { chromium, type Browser, type BrowserContext } from "playwright-core";
import { Semaphore } from "./limit.ts";
import type { Config } from "./config.ts";
import { checkURL, hostAllowed } from "./policy.ts";

export type FailureCode = "invalid_url" | "blocked" | "busy" | "timeout" | "render_failed";

export class RenderFailure extends Error {
  readonly code: FailureCode;

  constructor(code: FailureCode, message: string) {
    super(message);
    this.name = "RenderFailure";
    this.code = code;
  }
}

export interface Rendered {
  url: string;       // URL final, tras redirecciones
  status: number;    // HTTP status code of the main navigation
  html: string;      // HTML renderizado, truncado a maxHTMLBytes
  truncated: boolean;
}

export type Launcher = (cfg: Config) => Promise<Browser>;

// Without a configured proxy --no-proxy-server is passed: a system proxy that asks for credentials makes
// every page fail with ERR_INVALID_AUTH_CREDENTIALS. With ATLAS_BROWSER_PROXY that proxy is used.
export const launchChromium: Launcher = (cfg) =>
  chromium.launch({
    headless: true,
    executablePath: cfg.executablePath,
    args: ["--disable-dev-shm-usage", ...(cfg.proxy ? [] : ["--no-proxy-server"])],
    proxy: cfg.proxy
      ? { server: cfg.proxy.server, username: cfg.proxy.username, password: cfg.proxy.password }
      : undefined,
  });

// slot is a browser and how many pages are using it right now. A retired browser is closed when
// its last page finishes, so a restart does not cut off pages in progress.
interface Slot {
  browser: Browser;
  active: number;
  retired: boolean;
}

export class Renderer {
  private slot: Slot | null = null;
  private opening: Promise<Slot> | null = null;
  private renders = 0;
  private readonly sem: Semaphore;
  private readonly cfg: Config;
  private readonly launch: Launcher;

  constructor(cfg: Config, launch: Launcher = launchChromium) {
    this.cfg = cfg;
    this.launch = launch;
    this.sem = new Semaphore(cfg.concurrency);
  }

  // render returns the rendered HTML of rawURL or throws RenderFailure.
  async render(rawURL: string): Promise<Rendered> {
    const verdict = checkURL(rawURL);
    if (!verdict.ok) throw new RenderFailure(verdict.code, verdict.reason);

    const deadline = Date.now() + this.cfg.timeoutMs;
    const release = await this.acquireBefore(deadline);
    try {
      return await withTimeout(this.renderOnce(verdict.url.href, deadline), deadline);
    } finally {
      release();
    }
  }

  // close closes the current browser. Pages in progress finish before it closes.
  async close(): Promise<void> {
    if (this.slot) {
      this.slot.retired = true;
      if (this.slot.active === 0) await this.slot.browser.close().catch(() => {});
      this.slot = null;
    }
  }

  // acquireBefore waits for a slot in the semaphore, but not beyond the deadline.
  private async acquireBefore(deadline: number): Promise<() => void> {
    const pending = this.sem.acquire();
    let timer: NodeJS.Timeout | undefined;
    const expired = new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new RenderFailure("busy", "the worker is busy")), Math.max(0, deadline - Date.now()));
    });
    try {
      return await Promise.race([pending, expired]);
    } catch (err) {
      // If the wait expired, the slot is released when it arrives, so it is not lost.
      pending.then((release) => release()).catch(() => {});
      throw err;
    } finally {
      clearTimeout(timer);
    }
  }

  private async renderOnce(url: string, deadline: number): Promise<Rendered> {
    const slot = await this.currentSlot();
    slot.active++;
    let context: BrowserContext | undefined;
    try {
      context = await slot.browser.newContext({
        userAgent: this.cfg.userAgent,
        acceptDownloads: false,
        serviceWorkers: "block",
      });
      await context.route("**/*", async (route) => {
        const target = route.request().url();
        if (target.startsWith("data:") || target.startsWith("blob:")) return route.continue();
        const v = checkURL(target);
        if (!v.ok || !(await hostAllowed(v.url.hostname, this.cfg.allowPrivate))) {
          return route.abort("blockedbyclient");
        }
        return route.continue();
      });

      const page = await context.newPage();
      const remaining = () => Math.max(1, deadline - Date.now());
      const response = await page.goto(url, { waitUntil: "domcontentloaded", timeout: remaining() });
      // Waits for the resources that load content to finish; without a strict limit, some pages
      // have analytics requests that never end.
      await page.waitForLoadState("networkidle", { timeout: Math.min(5_000, remaining()) }).catch(() => {});

      const html = await page.content();
      const bytes = Buffer.from(html, "utf8");
      const truncated = bytes.byteLength > this.cfg.maxHTMLBytes;
      return {
        url: page.url(),
        status: response?.status() ?? 0,
        html: truncated ? bytes.subarray(0, this.cfg.maxHTMLBytes).toString("utf8") : html,
        truncated,
      };
    } catch (err) {
      // The Playwright detail is logged here; only the code reaches the client.
      console.error(`render ${url}:`, err instanceof Error ? err.message.split("\n")[0] : String(err));
      throw toFailure(err);
    } finally {
      if (context) await context.close().catch(() => {});
      this.finish(slot);
    }
  }

  // currentSlot returns the current browser, launching or restarting it if needed.
  private async currentSlot(): Promise<Slot> {
    if (this.slot && this.slot.browser.isConnected() && this.renders < this.cfg.maxRenders) {
      this.renders++;
      return this.slot;
    }
    if (!this.opening) {
      this.opening = this.openSlot().finally(() => {
        this.opening = null;
      });
    }
    const slot = await this.opening;
    this.renders++;
    return slot;
  }

  private async openSlot(): Promise<Slot> {
    if (this.slot) {
      // The previous one is replaced: it closes when its pages finish.
      const old = this.slot;
      old.retired = true;
      if (old.active === 0) await old.browser.close().catch(() => {});
    }
    const browser = await this.launch(this.cfg);
    const slot: Slot = { browser, active: 0, retired: false };
    this.slot = slot;
    this.renders = 0;
    browser.on("disconnected", () => {
      if (this.slot === slot) this.slot = null;
    });
    return slot;
  }

  private finish(slot: Slot): void {
    slot.active--;
    if (slot.retired && slot.active === 0) {
      slot.browser.close().catch(() => {});
    }
  }
}

// withTimeout fails with "timeout" if the operation does not finish before the deadline.
function withTimeout<T>(p: Promise<T>, deadline: number): Promise<T> {
  let timer: NodeJS.Timeout | undefined;
  const expired = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new RenderFailure("timeout", "the page took too long")), Math.max(0, deadline - Date.now()));
  });
  return Promise.race([p, expired]).finally(() => clearTimeout(timer));
}

// toFailure maps Playwright errors to protocol codes, without leaking internal details.
function toFailure(err: unknown): RenderFailure {
  if (err instanceof RenderFailure) return err;
  const message = err instanceof Error ? err.message : String(err);
  if (message.includes("ERR_BLOCKED_BY_CLIENT") || message.includes("blockedbyclient")) {
    return new RenderFailure("blocked", "the page tried to connect to a target that is not allowed");
  }
  if (err instanceof Error && err.name === "TimeoutError") {
    return new RenderFailure("timeout", "the page took too long");
  }
  return new RenderFailure("render_failed", "could not render the page");
}
