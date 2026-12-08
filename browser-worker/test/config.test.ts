import { test } from "node:test";
import assert from "node:assert/strict";
import { loadConfig } from "../src/config.ts";

test("sin ATLAS_BROWSER_PROXY no hay proxy explícito", () => {
  assert.equal(loadConfig({}).proxy, undefined);
});

test("ATLAS_BROWSER_PROXY toma servidor y credenciales del entorno", () => {
  const cfg = loadConfig({
    ATLAS_BROWSER_PROXY: "http://127.0.0.1:5000",
    ATLAS_BROWSER_PROXY_USER: "usuario",
    ATLAS_BROWSER_PROXY_PASS: "secreto",
  });
  assert.deepEqual(cfg.proxy, { server: "http://127.0.0.1:5000", username: "usuario", password: "secreto" });
});

test("el proxy sin credenciales no inventa usuario ni contraseña", () => {
  const cfg = loadConfig({ ATLAS_BROWSER_PROXY: "http://127.0.0.1:5000" });
  assert.deepEqual(cfg.proxy, { server: "http://127.0.0.1:5000", username: undefined, password: undefined });
});
