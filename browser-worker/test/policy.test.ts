import { test } from "node:test";
import assert from "node:assert/strict";
import { checkURL, hostAllowed, isPublicIP } from "../src/policy.ts";

test("checkURL accepts only http and https without credentials", () => {
  assert.equal(checkURL("https://onnasoft.us/es/blog").ok, true);
  assert.equal(checkURL("http://example.com/").ok, true);
  for (const bad of ["file:///etc/passwd", "ftp://a.org/", "javascript:alert(1)", "not a url", "https://user:pass@a.org/", "https://"]) {
    const v = checkURL(bad);
    assert.equal(v.ok, false, bad);
  }
});

test("isPublicIP bloquea rangos privados, loopback y enlace local", () => {
  for (const ip of ["127.0.0.1", "10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "::1", "::", "fe80::1", "fc00::1", "fd12::1", "::ffff:127.0.0.1", "::ffff:10.0.0.5"]) {
    assert.equal(isPublicIP(ip), false, ip);
  }
  for (const ip of ["8.8.8.8", "1.1.1.1", "172.32.0.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"]) {
    assert.equal(isPublicIP(ip), true, ip);
  }
});

test("hostAllowed rechaza IP privadas literales y localhost", async () => {
  assert.equal(await hostAllowed("127.0.0.1", false), false);
  assert.equal(await hostAllowed("[::1]", false), false);
  assert.equal(await hostAllowed("localhost", false), false);
  assert.equal(await hostAllowed("127.0.0.1", true), true, "with allowPrivate (tests only) it is allowed");
});
