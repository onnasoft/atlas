# OnnaSoft Atlas

**An extensible web crawling, indexing, and knowledge retrieval engine.**

Atlas is an open-source project focused on discovering, collecting, processing, indexing, and retrieving publicly available information from the web.

The initial focus is technical documentation, but Atlas is designed to evolve into a more general-purpose knowledge retrieval engine.

## Vision

The web contains an enormous amount of useful information, but accessing and retrieving that information efficiently remains a challenge.

Atlas aims to provide the infrastructure to build searchable knowledge collections from public web content, making that information accessible through APIs and, eventually, AI-powered tools.

Atlas is not intended to be just another chatbot or an LLM wrapper. Its foundation is a search and indexing engine that can operate independently of any language model.

## Architecture

Atlas follows a modular architecture with clearly separated responsibilities.

```text
Atlas
├── cmd/
│   └── atlas/
├── internal/
│   ├── crawler/
│   ├── scheduler/
│   ├── queue/
│   ├── document/
│   ├── indexing/
│   ├── embeddings/
│   ├── storage/
│   ├── search/
│   └── api/
│       ├── handlers/
│       ├── middleware/
│       └── routes/
└── pkg/
```

### Core components

| Component | Responsibility |
|---|---|
| Crawler | Discovers and retrieves web content |
| Scheduler | Coordinates crawling tasks and revisit schedules |
| Queue | Manages pending and processing jobs |
| Document | Represents and normalizes collected content |
| Indexing | Processes documents, creates chunks, and coordinates index updates |
| Embeddings | Generates vector representations through a provider interface |
| Storage | Defines provider-independent persistence and retrieval contracts |
| Search | Combines lexical and semantic retrieval and ranks results |
| API | Exposes Atlas functionality to external applications |

### Crawling strategy

Atlas prioritizes direct HTTP crawling using Go.

The crawler is expected to discover content through:

- `robots.txt` and its sitemap references.
- XML sitemaps.
- Links found in HTML documents.
- HTTP headers and metadata.
- Incremental crawling using HTTP caching mechanisms.

When available, Atlas may request Markdown representations through HTTP content negotiation (`Accept: text/markdown`). Otherwise, it will retrieve HTML and process it through an extraction pipeline.

### Browser Worker

Some websites require JavaScript execution to expose their content.

For those cases, Atlas will use an independent Browser Worker implemented in TypeScript, based on Playwright.

The Browser Worker will be an optional execution component. The Go crawler remains responsible for the main crawling workflow and will only delegate to the browser when necessary.

## Technology Stack

| Technology | Purpose |
|---|---|
| Go | Core engine and HTTP API |
| NATS JetStream | Persistent crawling queue and task delivery |
| Cloudflare D1 | Document content, metadata, chunks, and full-text search |
| Cloudflare Vectorize | Semantic vector index |
| Cloudflare Workers | Storage adapter exposing D1 and Vectorize to Atlas |
| atlas-embeddings (bge-base-en-v1.5) | Embedding generation, through the OpenAI embeddings API |
| TypeScript | Browser Worker |
| Playwright | JavaScript-rendered page retrieval |
| Gin | HTTP API framework |

Atlas accesses storage through provider interfaces. The initial Cloudflare implementation uses an HTTP adapter running as a Worker, so the Go core does not depend directly on D1 or Vectorize APIs. PostgreSQL may be added as an alternative provider if a concrete requirement justifies it.

The architecture is intentionally designed to evolve without requiring every component to become a distributed service from the beginning.

## Development Roadmap

### Phase 1 — Crawling foundation
- [x] Initialize the Go application.
- [x] Implement HTTP crawling.
- [x] Parse and respect `robots.txt`.
- [x] Discover URLs through sitemaps.
- [x] Extract links from HTML.
- [x] Implement URL normalization and deduplication.
- [x] Enforce crawling scope and per-domain limits.

### Phase 2 — Persistence and scheduling
- [ ] Define persistence contracts for crawl state, documents, and index records.
- [x] Implement persistent crawling state and URL deduplication.
- [x] Track URL processing states.
- [x] Implement retries and backoff.
- [x] Recover abandoned jobs.
- [x] Schedule incremental revisits.
- [x] Keep the crawling queue on NATS JetStream; do not couple it to the document storage provider.

### Phase 3 — Content processing
- [x] Implement HTML content extraction.
- [x] Support Markdown content negotiation.
- [x] Normalize documents.
- [x] Detect duplicate content.
- [x] Define stable document IDs and versioning.
- [x] Implement chunking with stable chunk IDs.
- [x] Define document and chunk schemas independently of the storage backend.

### Phase 4 — Storage foundation
- [x] Define the Go `StorageProvider` interface for document indexing, retrieval, deletion, and search.
- [x] Define an `EmbeddingProvider` interface independent of storage.
- [x] Implement the Cloudflare storage adapter as a Worker with authenticated internal endpoints.
- [x] Configure D1 for documents, chunks, metadata, and index state.
- [x] Add D1 schema migrations and indexes.
- [x] Enable and configure SQLite FTS5 in D1 for lexical search.
- [x] Implement idempotent document and chunk upserts.
- [x] Add deletion and document-version update behavior.
- [x] Add integration tests for the Worker adapter and D1 operations.

### Phase 5 — Search and retrieval
- [x] Implement lexical search with D1 FTS5.
- [x] Use BM25 ranking and support phrase queries.
- [x] Expose text search through the Atlas API.
- [x] Add filters and pagination.
- [ ] Evaluate lexical retrieval relevance.
- [x] Define a common search result model independent of the search backend.

### Phase 6 — Semantic and hybrid retrieval
- [x] Select and configure an embedding model and its dimensions.
- [x] Implement the embedding provider, initially using Workers AI or an external model.
- [ ] Generate embeddings for document chunks.
- [ ] Provision Cloudflare Vectorize and define its index configuration.
- [ ] Implement vector upserts, queries, and deletions through the Cloudflare Worker.
- [ ] Store stable document and chunk identifiers in Vectorize metadata.
- [ ] Implement semantic search and resolve vector results back to documents in D1.
- [ ] Combine lexical and vector results in a hybrid retrieval pipeline.
- [ ] Define ranking, score normalization, and tie-breaking behavior.
- [ ] Implement idempotent retries for partial indexing failures.
- [ ] Track indexing states and reconcile D1 records with Vectorize.
- [ ] Implement incremental updates and stale-vector cleanup.
- [ ] Evaluate recall, ranking quality, latency, and indexing throughput.

### Phase 7 — Integrations
- [ ] Implement an MCP adapter.
- [ ] Expose a search tool for AI agents.
- [ ] Explore a conversational interface.
- [ ] Evaluate additional integrations.

### Phase 8 — Browser Worker
- [ ] Implement the TypeScript worker.
- [ ] Integrate Playwright.
- [ ] Define communication between the Go core and browser workers.
- [ ] Add execution limits and worker lifecycle management.

## Design Principles

- **Product first:** Technology choices must solve real problems.
- **Modularity:** Components should have clear responsibilities and boundaries.
- **Incremental complexity:** Introduce distributed infrastructure only when actual requirements justify it.
- **Open source:** Build tools that can be inspected, extended, and improved by the community.
- **Security by design:** Treat remote content as untrusted input and enforce strict network access policies.
- **Extensibility:** Keep the core independent of specific AI models, storage providers, and external interfaces.
- **Provider independence:** Keep crawling, document processing, embeddings, and search independent of Cloudflare-specific APIs.
- **Index consistency:** Treat D1 as the source of truth for documents and metadata; treat Vectorize as a derived index that can be rebuilt or reconciled.

## Security Considerations

Crawling arbitrary URLs introduces security risks.

Atlas must account for:

- Server-Side Request Forgery (SSRF).
- Access to localhost, private networks, and cloud metadata endpoints.
- Redirects to restricted destinations.
- DNS rebinding.
- Resource exhaustion and abusive crawling.
- Malicious or adversarial web content.

Robots directives and crawling policies must be respected, but they are not a substitute for network-level security controls.

Indexed content must always be treated as untrusted data, especially when consumed by AI agents or language models.

## Admin Dashboard

Atlas includes a minimal administrative dashboard with a login page and a protected `/admin` area. It is served by the Go application itself: templates, CSS, and JavaScript are embedded into the binary. There is no separate frontend project.

**Stack:** Go, Gin, `html/template`, HTMX, Alpine.js, and Tailwind CSS.

### Configuration

Atlas reads its settings from **`atlas.yaml`** in the project directory. Copy `atlas.example.yaml` to `atlas.yaml` and edit it. `atlas.yaml` is git-ignored, so each machine keeps its own copy. Set `ATLAS_CONFIG` to use another path.

Secrets do not go in the YAML file. Write them as `${VARIABLE}` and Atlas reads the value from the environment. For local development, put the variables in `.env` (copy `.env.example`); Atlas loads it at startup, and variables already set in the real environment take precedence. `.env` is git-ignored. A different path can be set with `ATLAS_ENV_FILE`.

```yaml
server:
  addr: ":8080"
  log_format: text        # text o json
  cookie_secure: false    # true si sirves Atlas por HTTPS

admin:
  username: admin@example.com
  password_hash: ${ATLAS_ADMIN_PASSWORD_HASH}   # viene de .env
```

| Key | Default | Description |
|---|---|---|
| `server.addr` | `:8080` | Listen address. |
| `server.log_format` | `text` | `text` or `json`. |
| `server.cookie_secure` | `false` | Set to `true` when serving over HTTPS, so the session cookie is only sent over TLS. |
| `admin.username` | — | Username or email of the administrator. |
| `admin.password_hash` | — | bcrypt hash of the password. Recommended. |
| `admin.password` | — | Plaintext password, hashed at startup. Only for local development. |

Provide either `admin.password_hash` or `admin.password`. If neither is set, the login is disabled and Atlas logs a warning.

Generate a hash with any bcrypt tool, for example:

```bash
htpasswd -bnBC 10 "" 'your-password' | tr -d ':\n'
```

### Running locally

Put the hash in `.env` as `ATLAS_ADMIN_PASSWORD_HASH=...`, set `admin.username` in `atlas.yaml`, and run:

```bash
make run
```

Then open <http://localhost:8080/login> and sign in. After a successful login you are redirected to `/admin`.

### Building with embedded assets

The compiled Tailwind stylesheet lives in `internal/api/web/static/css/app.css` and is embedded at build time. Regenerate it whenever you change templates or `internal/api/web/src/input.css`:

```bash
make css     # downloads the Tailwind standalone CLI to bin/ on first use, then compiles the CSS
make build   # produces bin/atlas with all assets embedded
./bin/atlas
```

The Tailwind CLI is a standalone binary, so no Node.js is needed. Commit the generated `app.css` so that `go build` works without running `make css`.

### Security

- Passwords are stored only as bcrypt hashes. Login failures return the same message whether the user exists or not, and the bcrypt check always runs to keep timing similar.
- Sessions are server-side. The browser only holds a random token in an `HttpOnly`, `SameSite=Lax` cookie (`Secure` when `server.cookie_secure` is `true`). Tokens are stored hashed (SHA-256) and sessions expire after 2 hours of inactivity.
- The session ID is rotated on login, which prevents session fixation. Logout invalidates the session on the server.
- Every state-changing request (`POST`, `PUT`, `PATCH`, `DELETE`) requires a CSRF token bound to the session. HTMX sends it in the `X-CSRF-Token` header and forms send it as `csrf_token`.
- `/admin` responses carry a Content-Security-Policy and `frame-ancestors 'none'`, and are not cached.
- Sessions live in memory. Restarting Atlas logs everyone out. Login attempts are not rate-limited yet.

### Tests

```bash
make test
```

## Crawler

The crawler has two parts with separate responsibilities:

- **PostgreSQL** holds the state of every URL (`crawl_urls`): its state, attempts, next run time, ETag and `Last-Modified`. It is the source of truth for deduplication, retries and revisits, so state survives restarts.
- **NATS JetStream** carries the work: the scheduler publishes each due URL as a dispatch on the `atlas.crawl.urls` subject of the `ATLAS_CRAWL` stream, and workers consume it. The queue does not know about document storage.

The scheduler runs every second. It returns abandoned dispatches (expired leases) to `pending`, then claims the due URLs, marks them `in_flight` with a lease, and publishes them.

### URL states

| State | Meaning |
|---|---|
| `pending` | Waiting to be dispatched. |
| `in_flight` | Dispatched; the worker holds a lease. If the lease expires, the scheduler returns the URL to `pending`. |
| `done` | Processed. It is revisited after `crawler.revisit_interval`. |
| `failed` | Transient error (network, 429, 5xx). Retried with exponential backoff: 30 s, doubling, capped at 1 h. |
| `dead` | Failed `crawler.max_attempts` times. Not retried. |
| `skipped` | Discarded by policy: outside scope, blocked by `robots.txt`, 404/410, page limit, redirect to another host. |

Revisits are incremental: Atlas sends `If-None-Match` and `If-Modified-Since`, and a `304 Not Modified` response marks the page `done` without processing its links again.

Start a local NATS server with JetStream and a PostgreSQL database (both require Docker):

```bash
make nats       # NATS en el puerto 4222
make postgres   # PostgreSQL 16 en el puerto 5433
```

`make postgres` uses port 5433 so it does not clash with a PostgreSQL server already listening on 5432. Put the connection string in `.env` (see `.env.example`), then enable the crawler in `atlas.yaml`:

```yaml
crawler:
  enabled: true
```

Then run `make run`, sign in to the admin panel, and add the sites to crawl (see below). Migrations run automatically at startup.

### Managing crawl seeds

A seed is a start URL. Its host becomes part of the crawling scope: the crawler only follows links within hosts that have a seed. Seeds are stored in a NATS KV bucket (`ATLAS_CRAWL_SEEDS`, the name of the bucket in NATS), so they survive restarts. There is one seed per host.

These endpoints require an admin session and the CSRF token (header `X-CSRF-Token`, or field `csrf_token` in forms), like the rest of the panel:

| Method | Path | Description |
|---|---|---|
| `GET` | `/admin/crawl/seeds` | List the seeds. |
| `POST` | `/admin/crawl/seeds` | Add a seed. Body: `{"url": "https://docs.example.com/"}`. Returns `201`, `400` for an invalid URL, or `409` if the host already has a seed. |
| `DELETE` | `/admin/crawl/seeds/{host}` | Remove a host from the scope. Returns `204`, or `404` if it does not exist. |

Queued URLs from a removed host are discarded when they are processed.

| Key | Default | Description |
|---|---|---|
| `nats.url` | `nats://127.0.0.1:4222` | NATS server with JetStream. |
| `database.url` | — | PostgreSQL connection string. Required when the crawler is enabled. |
| `crawler.enabled` | `false` | Starts the crawler. |
| `crawler.user_agent` | `AtlasBot/0.1 (+https://github.com/onnasoft/atlas)` | Sent on every request and used to match `robots.txt` groups. |
| `crawler.max_depth` | `3` | Maximum link hops from a seed or sitemap. |
| `crawler.max_pages_per_host` | `1000` | Pages downloaded per host in one run. |
| `crawler.delay` | `1s` | Minimum wait between requests to the same host. A larger `Crawl-delay` from `robots.txt` wins. |
| `crawler.workers` | `4` | Tasks processed in parallel. |
| `crawler.revisit_interval` | `24h` | How often a processed page is visited again. |
| `crawler.max_attempts` | `5` | Failed attempts before a URL is marked `dead`. |
| `crawler.lease` | `5m` | How long a worker may hold a dispatch before the scheduler reclaims it. |
| `crawler.dispatch_batch` | `100` | URLs dispatched per scheduler cycle. |

Limitations for now: `.xml.gz` sitemaps are not decompressed, only `<a href>` links are followed, and the per-host page limit counts within a single run. If the NATS server stops after a worker received a message but before it was acknowledged, JetStream redelivers it after 2 minutes; the state in PostgreSQL keeps the result consistent.

### Content processing

For each page the crawler downloads, it builds a document in `internal/document`:

- **Negotiation:** the crawler asks for `text/markdown` first, then HTML. A Markdown response is used as is; an HTML response is converted to Markdown-like text.
- **HTML extraction:** the text comes from `<main>`, or `<article>`, or `<body>`, in that order. Scripts, styles, navigation, footers and forms are dropped. The title, description, language and `<link rel="canonical">` are read from the head. A canonical link to another host is ignored.
- **Normalization:** Unicode NFC, LF line endings, collapsed spaces, at most one blank line in a row. The same content always gives the same text and the same `content_hash`.
- **Identity:** the document ID is the SHA-256 of its canonical URL. A changed content hash increments `version`. Chunks have IDs derived from the document ID and their position, and their text is split between paragraphs (about 1200 bytes each), starting a new chunk at each heading.
- **Duplicates:** the PostgreSQL table `documents` stores the version, hash and `duplicate_of` for each URL. A document whose content matches an earlier one is recorded as a duplicate and is not sent to storage the first time. If an already-stored page changes to match another, it is still sent so the storage gets the new content.

Order of operations per page: look up the index, send to `atlas-storage` if needed, then commit the version. If the send fails, the commit does not happen and the task is retried with backoff, so nothing is marked as stored when it was not.

Chunks are computed but not stored yet. Persisting chunks and indexing them for search belongs to phases 4 and 5.

## Embeddings

Atlas computes every vector itself, with one model, and sends the vectors to the storage. Documents and search queries are then comparable, and no storage provider decides which model is used.

`internal/embedding` defines `Provider` (model name, dimensions, `Embed`) and one implementation: a client for the OpenAI embeddings API. It works with OpenAI or with any server that implements the same endpoint. The default server is [atlas-embeddings](../atlas-embeddings), a Python service that runs `BAAI/bge-base-en-v1.5` (768 dimensions) locally.

```yaml
embeddings:
  base_url: "http://127.0.0.1:8081/v1"   # cualquier servicio con POST /v1/embeddings
  api_key: ${ATLAS_EMBEDDINGS_API_KEY}   # viene de .env
  model: bge-base-en-v1.5
  dimensions: 768
  timeout: 60s
```

| Key | Description |
|---|---|
| `embeddings.base_url` | Base URL of the embeddings API. Required when `storage.url` is set. |
| `embeddings.api_key` | Bearer key. Must match the server's key. |
| `embeddings.model` | Model name. Stored with each vector, so a vector from another model is never mixed in. |
| `embeddings.dimensions` | Size of each vector. Must match the Vectorize index (768). |
| `embeddings.timeout` | Timeout per request. Default `60s`. |

The client rejects responses from a different model, vectors with the wrong size, and responses that do not match the request. A document is embedded only when it is about to be sent to the storage, so unchanged pages and duplicates cost nothing.

## Search

Two searches, both returning the same result model (`internal/search`: `Hit` and `Page`):

- **Lexical** (`GET /api/v1/search`): full text with FTS5 and BM25 ranking, over chunks. Phrases go in quotes: `q="caché del navegador"`. Filters: `source` (`html` or `markdown`) and `url_prefix`. Pagination: `limit` (1 to 50, default 10) and `offset`. Requires an admin session, like the rest of the panel: search returns crawled content, and it stays private until you decide otherwise.
- **Semantic**: the storage client sends the query vector computed by Atlas. There is no endpoint for it yet; it arrives with hybrid retrieval in phase 6.

```bash
curl -b cookies.txt "http://localhost:8080/api/v1/search?q=%22cach%C3%A9+del+navegador%22&source=html&limit=10"
```

Relevance is measured on a small fixed set in the storage tests. It shows the ranking works on simple cases; it is not an evaluation of quality on a real corpus, so that item stays open.

## Storage service

Documents are stored by [atlas-storage-cloudflare](../atlas-storage-cloudflare), a Cloudflare Workers project that keeps the text in D1 and the embeddings in Vectorize. Atlas talks to it over HTTP:

```yaml
storage:
  url: "https://atlas-storage.<tu-subdominio>.workers.dev"   # vacío: no se usa
  token: ${ATLAS_STORAGE_TOKEN}                              # viene de .env
```

| Key | Description |
|---|---|
| `storage.url` | Base URL of the deployed service. If empty, storage is not used. |
| `storage.token` | Bearer token; must match the `STORAGE_TOKEN` secret of the Worker. Required when the URL is set. |

At startup Atlas checks that the service responds and logs a warning if it does not. The Go client lives in `internal/storage`. The service stores the vectors that Atlas sends and searches with the vector of the query; it never generates embeddings.

The crawler depends only on the `document.Sink` and `document.Index` interfaces, not on Cloudflare. `storage.Provider` describes what any storage backend must offer: put, get, delete and search.

What gets stored and when:

- **Index state** (version, content hash, duplicates) lives in Atlas's PostgreSQL `documents` table. The service receives those values with each document and keeps them, but does not decide them.
- **New or changed documents** are embedded by Atlas and sent to the service with their chunks and vector. Duplicates are sent only when the URL already had a stored version, so the service never keeps stale content.
- **Pages that disappear**: when a URL that had a stored document returns 404 or 410, Atlas deletes the document from the service first and then from its own index. If the service is down, the URL is retried with backoff and the index keeps pointing at the document until the deletion succeeds.

## Project Status

Atlas is in its initial development stage.

The architecture and roadmap describe the intended direction of the project, not a claim that all listed capabilities are already implemented.

## License

To be defined.# atlas
