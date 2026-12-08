// Renderiza una página con Chromium: ejecuta su JavaScript y devuelve el HTML resultante.
//
// Garantías:
//   - Solo URLs http/https públicas: cada petición de red de la página (incluidas redirecciones y
//     recursos) pasa por la política de red; lo que no cumple se aborta.
//   - Tiempo máximo por página, contando la espera en la cola.
//   - Número máximo de páginas en paralelo.
//   - El navegador se reinicia tras maxRenders páginas, sin cortar las que siguen abiertas.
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
  status: number;    // código HTTP de la navegación principal
  html: string;      // HTML renderizado, truncado a maxHTMLBytes
  truncated: boolean;
}

export type Launcher = (cfg: Config) => Promise<Browser>;

// Sin proxy configurado se pasa --no-proxy-server: un proxy del sistema que pida credenciales hace
// fallar todas las páginas con ERR_INVALID_AUTH_CREDENTIALS. Con ATLAS_BROWSER_PROXY se usa ese proxy.
export const launchChromium: Launcher = (cfg) =>
  chromium.launch({
    headless: true,
    executablePath: cfg.executablePath,
    args: ["--disable-dev-shm-usage", ...(cfg.proxy ? [] : ["--no-proxy-server"])],
    proxy: cfg.proxy
      ? { server: cfg.proxy.server, username: cfg.proxy.username, password: cfg.proxy.password }
      : undefined,
  });

// slot es un navegador y cuántas páginas usan ahora mismo. Un navegador retirado se cierra cuando
// su última página termina, así un reinicio no corta páginas en curso.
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

  // render devuelve el HTML renderizado de rawURL o lanza RenderFailure.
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

  // close cierra el navegador actual. Las páginas en curso terminan antes de cerrarse.
  async close(): Promise<void> {
    if (this.slot) {
      this.slot.retired = true;
      if (this.slot.active === 0) await this.slot.browser.close().catch(() => {});
      this.slot = null;
    }
  }

  // acquireBefore espera un lugar en el semáforo, pero no más allá del deadline.
  private async acquireBefore(deadline: number): Promise<() => void> {
    const pending = this.sem.acquire();
    let timer: NodeJS.Timeout | undefined;
    const expired = new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new RenderFailure("busy", "el worker está ocupado")), Math.max(0, deadline - Date.now()));
    });
    try {
      return await Promise.race([pending, expired]);
    } catch (err) {
      // Si la espera venció, el lugar se libera cuando llegue, para no perderlo.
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
      // Espera a que terminen los recursos que cargan contenido; sin límite estricto, algunas páginas
      // tienen peticiones de analítica que nunca acaban.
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
      // El detalle de Playwright se registra aquí; al cliente solo llega el código.
      console.error(`render ${url}:`, err instanceof Error ? err.message.split("\n")[0] : String(err));
      throw toFailure(err);
    } finally {
      if (context) await context.close().catch(() => {});
      this.finish(slot);
    }
  }

  // currentSlot devuelve el navegador vigente, lanzándolo o reiniciándolo si hace falta.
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
      // El anterior se sustituye: se cierra cuando sus páginas terminen.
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

// withTimeout falla con "timeout" si la operación no termina antes del deadline.
function withTimeout<T>(p: Promise<T>, deadline: number): Promise<T> {
  let timer: NodeJS.Timeout | undefined;
  const expired = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new RenderFailure("timeout", "la página tardó demasiado")), Math.max(0, deadline - Date.now()));
  });
  return Promise.race([p, expired]).finally(() => clearTimeout(timer));
}

// toFailure traduce los errores de Playwright a códigos del protocolo, sin filtrar detalles internos.
function toFailure(err: unknown): RenderFailure {
  if (err instanceof RenderFailure) return err;
  const message = err instanceof Error ? err.message : String(err);
  if (message.includes("ERR_BLOCKED_BY_CLIENT") || message.includes("blockedbyclient")) {
    return new RenderFailure("blocked", "la página intentó conectarse a un destino no permitido");
  }
  if (err instanceof Error && err.name === "TimeoutError") {
    return new RenderFailure("timeout", "la página tardó demasiado");
  }
  return new RenderFailure("render_failed", "no se pudo renderizar la página");
}
