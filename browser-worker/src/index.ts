// Punto de entrada: recibe peticiones de renderizado por NATS y responde con el HTML renderizado.
// Varios workers pueden correr a la vez: comparten la cola "browser", así cada petición va a uno solo.
import { connect, type Msg } from "@nats-io/transport-node";
import { loadConfig } from "./config.ts";
import { Renderer, RenderFailure } from "./render.ts";
import { encodeReply, parseRequest, type Reply } from "./protocol.ts";

const cfg = loadConfig();
const renderer = new Renderer(cfg);
const nc = await connect({ servers: cfg.natsURL, name: "atlas-browser-worker" });
console.log(`browser worker escuchando ${cfg.subject} en ${cfg.natsURL} (concurrencia ${cfg.concurrency})`);

const sub = nc.subscribe(cfg.subject, {
  queue: "browser",
  callback: (err, msg: Msg) => {
    if (err) {
      console.error("error de suscripción:", err.message);
      return;
    }
    void handle(msg);
  },
});

async function handle(msg: Msg): Promise<void> {
  const req = parseRequest(msg.data);
  if (!req) {
    msg.respond(encodeReply({ ok: false, code: "invalid_request", error: 'se esperaba {"url": "..."}' }));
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
      reply = { ok: false, code: "render_failed", error: "no se pudo renderizar la página" };
    }
    console.log(`fallo ${req.url} code=${reply.ok ? "" : reply.code}`);
  }
  msg.respond(encodeReply(reply));
}

// Apagado ordenado: deja de aceptar peticiones, termina las que están en curso y cierra el navegador.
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
