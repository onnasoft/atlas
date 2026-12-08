// Rendering tests with a real Chromium. They need a browser: ATLAS_BROWSER_EXECUTABLE or
// /usr/bin/google-chrome. Without a browser, the tests are skipped.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { createServer, type Server } from "node:http";
import { existsSync } from "node:fs";
import type { AddressInfo } from "node:net";
import { loadConfig } from "../src/config.ts";
import { Renderer, RenderFailure } from "../src/render.ts";

const chrome = process.env.ATLAS_BROWSER_EXECUTABLE || "/usr/bin/google-chrome";
const hasChrome = existsSync(chrome);
const skip = hasChrome ? false : `no browser in ${chrome}`;

const SPA = `<!doctype html><html lang="en"><head><title>SPA</title></head><body><div id="app"></div>
<script>document.getElementById('app').innerHTML = '<main><h1>Content rendered by JS</h1><p>Enough dynamic text for the crawler.</p></main>';</script>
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
      // Never responds: to test the time limit.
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
    ATLAS_BROWSER_ALLOW_PRIVATE: "1", // the test server is on 127.0.0.1
    ATLAS_BROWSER_TIMEOUT_MS: "20000",
    ...over,
  });
}

test("renders a page that builds its content with JavaScript", { skip }, async () => {
  const r = new Renderer(cfgCon());
  try {
    const out = await r.render(`${base}/spa`);
    assert.equal(out.status, 200);
    assert.equal(out.truncated, false);
    assert.match(out.html, /Content rendered by JS/, "the content must come from JavaScript, not from the original HTML");
    assert.match(out.url, /\/spa$/);
  } finally {
    await r.close();
  }
});

test("blocks private targets when the policy is active", { skip }, async () => {
  const r = new Renderer(cfgCon({ ATLAS_BROWSER_ALLOW_PRIVATE: "0" }));
  try {
    await assert.rejects(r.render(`${base}/spa`), (err: unknown) => err instanceof RenderFailure && err.code === "blocked");
  } finally {
    await r.close();
  }
});

test("rejects invalid URLs without opening the browser", { skip }, async () => {
  const r = new Renderer(cfgCon());
  try {
    await assert.rejects(r.render("file:///etc/passwd"), (err: unknown) => err instanceof RenderFailure && err.code === "invalid_url");
  } finally {
    await r.close();
  }
});

test("cuts off a page that takes longer than the time limit", { skip }, async () => {
  const r = new Renderer(cfgCon({ ATLAS_BROWSER_TIMEOUT_MS: "2000" }));
  try {
    await assert.rejects(r.render(`${base}/lenta`), (err: unknown) => err instanceof RenderFailure && err.code === "timeout");
  } finally {
    await r.close();
  }
});

test("restarts the browser after maxRenders without failing", { skip }, async () => {
  const r = new Renderer(cfgCon({ ATLAS_BROWSER_MAX_RENDERS: "1" }));
  try {
    const a = await r.render(`${base}/spa`);
    const b = await r.render(`${base}/spa`);
    assert.match(a.html, /rendered/);
    assert.match(b.html, /rendered/);
  } finally {
    await r.close();
  }
});
