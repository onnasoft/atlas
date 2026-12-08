import { test } from "node:test";
import assert from "node:assert/strict";
import { parseRequest, encodeReply } from "../src/protocol.ts";

test("parseRequest accepts {url} and rejects anything else", () => {
  const enc = (s: string) => new TextEncoder().encode(s);
  assert.deepEqual(parseRequest(enc('{"url":"https://a.org/"}')), { url: "https://a.org/" });
  assert.equal(parseRequest(enc('{"url":5}')), null);
  assert.equal(parseRequest(enc("not json")), null);
  assert.equal(parseRequest(enc("{}")), null);
});

test("encodeReply produce JSON decodificable", () => {
  const out = JSON.parse(new TextDecoder().decode(encodeReply({ ok: false, code: "blocked", error: "x" })));
  assert.deepEqual(out, { ok: false, code: "blocked", error: "x" });
});
