// Entry point: receives rendering requests over NATS and replies with the rendered HTML.
// Several workers can run at the same time: they share the "browser" queue, so each request goes to only one.
import { connect, type Msg } from "@nats-io/transport-node";
import { loadConfig } from "./config.ts";
import { Renderer, RenderFailure } from "./render.ts";
import { encodeReply, parseRequest, type Reply } from "./protocol.ts";

const cfg = loadConfig();
const renderer = new Renderer(cfg);
const nc = await connect({ servers: cfg.natsURL, name: "atlas-browser-worker" });
console.log(`browser worker listening on ${cfg.subject} at ${cfg.natsURL} (concurrency ${cfg.concurrency})`);

const sub = nc.subscribe(cfg.subject, {
  queue: "browser",
  callback: (err, msg: Msg) => {
    if (err) {
      console.error("subscription error:", err.message);
      return;
    }
    void handle(msg);
  },
});

async function handle(msg: Msg): Promise<void> {
  const req = parseRequest(msg.data);
  if (!req) {
    msg.respond(encodeReply({ ok: false, code: "invalid_request", error: 'expected {"url": "..."}' }));
    return;
  }
  let reply: Reply;
  try {
    const rendered = await renderer.render(req.url);
    reply = { ok: true, ...rendered };
    console.log(`ok ${req.url} status=${rendered.status} bytes=${rendered.html.length} truncated=${rendered.truncated}`);
  } catch (err) {
    if (err instanceof RenderFailure) {
      reply = { ok: false, code: err.code, error: err.message };
    } else {
      console.error("error inesperado:", err);
      reply = { ok: false, code: "render_failed", error: "could not render the page" };
    }
    console.log(`fallo ${req.url} code=${reply.ok ? "" : reply.code}`);
  }
  msg.respond(encodeReply(reply));
}

// Graceful shutdown: stops accepting requests, finishes the ones in progress and closes the browser.
let stopping = false;
async function shutdown(signal: string): Promise<void> {
  if (stopping) return;
  stopping = true;
  console.log(`apagando (${signal})`);
  sub.unsubscribe();
  await nc.drain().catch(() => {});
  await renderer.close();
  process.exit(0);
}
process.on("SIGINT", () => void shutdown("SIGINT"));
process.on("SIGTERM", () => void shutdown("SIGTERM"));
