import { test } from "node:test";
import assert from "node:assert/strict";
import { Semaphore } from "../src/limit.ts";

test("Semaphore no deja correr más tareas que su límite", async () => {
  const sem = new Semaphore(2);
  let running = 0;
  let peak = 0;
  await Promise.all(Array.from({ length: 6 }, async () => {
    const release = await sem.acquire();
    running++;
    peak = Math.max(peak, running);
    await new Promise((r) => setTimeout(r, 10));
    running--;
    release();
  }));
  assert.equal(peak, 2);
});

test("liberar dos veces no libera dos lugares", async () => {
  const sem = new Semaphore(1);
  const release = await sem.acquire();
  release();
  release();
  const first = await sem.acquire();
  let second = false;
  void sem.acquire().then(() => (second = true));
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(second, false);
  first();
});
