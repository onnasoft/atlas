// Pruebas de renderizado con Chromium real. Necesitan un navegador: ATLAS_BROWSER_EXECUTABLE o
// /usr/bin/google-chrome. Sin navegador, las pruebas se omiten.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { createServer, type Server } from "node:http";
import { existsSync } from "node:fs";
import type { AddressInfo } from "node:net";
import { loadConfig } from "../src/config.ts";
import { Renderer, RenderFailure } from "../src/render.ts";

const chrome = process.env.ATLAS_BROWSER_EXECUTABLE || "/usr/bin/google-chrome";
const hasChrome = existsSync(chrome);
const skip = hasChrome ? false : `no hay navegador en ${chrome}`;

const SPA = `<!doctype html><html lang="es"><head><title>SPA</title></head><body><div id="app"></div>
<script>document.getElementById('app').innerHTML = '<main><h1>Contenido renderizado por JS</h1><p>Texto dinámico suficiente para el rastreador.</p></main>';</script>
</body></html>`;

let server: Server;
let base: string;
const sockets = new Set<import("node:net").Socket>();

before(async () => {
  server = createServer((req, res) => {
    if (req.url === "/spa") {
      res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
      res.end(SPA);
    } else if (req.url === "/lenta") {
      // No responde nunca: para probar el tiempo límite.
    } else {
      res.writeHead(404).end("no");
    }
  });
  server.on("connection", (s) => {
    sockets.add(s);
    s.on("close", () => sockets.delete(s));
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", () => resolve()));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});

after(() => {
  for (const s of sockets) s.destroy();
  server.close();
});

function cfgCon(over: Record<string, string> = {}) {
  return loadConfig({
    ATLAS_BROWSER_EXECUTABLE: chrome,
    ATLAS_BROWSER_ALLOW_PRIVATE: "1", // el servidor de prueba está en 127.0.0.1
    ATLAS_BROWSER_TIMEOUT_MS: "20000",
    ...over,
  });
}

test("renderiza una página que construye su contenido con JavaScript", { skip }, async () => {
  const r = new Renderer(cfgCon());
  try {
    const out = await r.render(`${base}/spa`);
    assert.equal(out.status, 200);
    assert.equal(out.truncated, false);
    assert.match(out.html, /Contenido renderizado por JS/, "el contenido debe venir del JavaScript, no del HTML original");
    assert.match(out.url, /\/spa$/);
  } finally {
    await r.close();
  }
});

test("bloquea destinos privados cuando la política está activa", { skip }, async () => {
  const r = new Renderer(cfgCon({ ATLAS_BROWSER_ALLOW_PRIVATE: "0" }));
  try {
    await assert.rejects(r.render(`${base}/spa`), (err: unknown) => err instanceof RenderFailure && err.code === "blocked");
  } finally {
    await r.close();
  }
});

test("rechaza URLs no válidas sin abrir el navegador", { skip }, async () => {
  const r = new Renderer(cfgCon());
  try {
    await assert.rejects(r.render("file:///etc/passwd"), (err: unknown) => err instanceof RenderFailure && err.code === "invalid_url");
  } finally {
    await r.close();
  }
});

test("corta una página que tarda más que el tiempo límite", { skip }, async () => {
  const r = new Renderer(cfgCon({ ATLAS_BROWSER_TIMEOUT_MS: "2000" }));
  try {
    await assert.rejects(r.render(`${base}/lenta`), (err: unknown) => err instanceof RenderFailure && err.code === "timeout");
  } finally {
    await r.close();
  }
});

test("reinicia el navegador tras maxRenders sin fallar", { skip }, async () => {
  const r = new Renderer(cfgCon({ ATLAS_BROWSER_MAX_RENDERS: "1" }));
  try {
    const a = await r.render(`${base}/spa`);
    const b = await r.render(`${base}/spa`);
    assert.match(a.html, /renderizado/);
    assert.match(b.html, /renderizado/);
  } finally {
    await r.close();
  }
});
