import { test } from "node:test";
import assert from "node:assert/strict";
import { loadConfig } from "../src/config.ts";

test("without ATLAS_BROWSER_PROXY there is no explicit proxy", () => {
  assert.equal(loadConfig({}).proxy, undefined);
});

test("ATLAS_BROWSER_PROXY takes the server and credentials from the environment", () => {
  const cfg = loadConfig({
    ATLAS_BROWSER_PROXY: "http://127.0.0.1:5000",
    ATLAS_BROWSER_PROXY_USER: "usuario",
    ATLAS_BROWSER_PROXY_PASS: "secreto",
  });
  assert.deepEqual(cfg.proxy, { server: "http://127.0.0.1:5000", username: "usuario", password: "secreto" });
});

test("a proxy without credentials does not invent a user or password", () => {
  const cfg = loadConfig({ ATLAS_BROWSER_PROXY: "http://127.0.0.1:5000" });
  assert.deepEqual(cfg.proxy, { server: "http://127.0.0.1:5000", username: undefined, password: undefined });
});
