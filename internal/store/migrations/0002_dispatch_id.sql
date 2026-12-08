-- Cada despacho a NATS recibe un identificador único. Se usa como ID del mensaje (para que una
-- revisita no sea descartada como duplicada por JetStream) y para reconocer el intento vigente.
ALTER TABLE crawl_urls ADD COLUMN dispatch_id TEXT NOT NULL DEFAULT '';
