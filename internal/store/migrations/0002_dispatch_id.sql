-- Each dispatch to NATS gets a unique identifier. It is used as the message ID (so that a
-- revisit is not discarded as a duplicate by JetStream) and to recognize the current attempt.
ALTER TABLE crawl_urls ADD COLUMN dispatch_id TEXT NOT NULL DEFAULT '';
