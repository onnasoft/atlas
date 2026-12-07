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
| Indexing | Processes documents and builds searchable indexes |
| Search | Retrieves relevant indexed content |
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
| PostgreSQL | Metadata, crawling state, and persistent job queue |
| TypeScript | Browser Worker |
| Playwright | JavaScript-rendered page retrieval |
| Gin | HTTP API framework |

The architecture is intentionally designed to evolve without requiring every component to become a distributed service from the beginning.

## Development Roadmap

### Phase 1 — Crawling foundation
- [ ] Initialize the Go application.
- [ ] Implement HTTP crawling.
- [ ] Parse and respect `robots.txt`.
- [ ] Discover URLs through sitemaps.
- [ ] Extract links from HTML.
- [ ] Implement URL normalization and deduplication.
- [ ] Enforce crawling scope and per-domain limits.

### Phase 2 — Persistence and scheduling
- [ ] Integrate PostgreSQL.
- [ ] Implement persistent crawling jobs.
- [ ] Track URL processing states.
- [ ] Implement retries and backoff.
- [ ] Recover abandoned jobs.
- [ ] Schedule incremental revisits.

### Phase 3 — Content processing
- [ ] Implement HTML content extraction.
- [ ] Support Markdown content negotiation.
- [ ] Normalize documents.
- [ ] Detect duplicate content.
- [ ] Store document metadata and content.

### Phase 4 — Search engine
- [ ] Implement lexical indexing.
- [ ] Add BM25-based retrieval.
- [ ] Expose search through the API.
- [ ] Add filters and pagination.
- [ ] Evaluate retrieval relevance.

### Phase 5 — Advanced retrieval
- [ ] Add semantic search.
- [ ] Explore hybrid retrieval.
- [ ] Improve ranking and relevance.
- [ ] Implement incremental index updates.

### Phase 6 — Integrations
- [ ] Implement an MCP adapter.
- [ ] Expose a search tool for AI agents.
- [ ] Explore a conversational interface.
- [ ] Evaluate additional integrations.

### Phase 7 — Browser Worker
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
- **Extensibility:** Keep the core independent of specific AI models and external interfaces.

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

The initial administrator is configured through environment variables. Credentials are never hardcoded.

| Variable | Required | Description |
|---|---|---|
| `ATLAS_ADMIN_USERNAME` | Yes | Username or email of the administrator. |
| `ATLAS_ADMIN_PASSWORD_HASH` | Yes* | bcrypt hash of the password. Recommended. |
| `ATLAS_ADMIN_PASSWORD` | Yes* | Plaintext password, hashed at startup. Only for local development. |
| `ATLAS_COOKIE_SECURE` | No | Set to `true` when serving over HTTPS, so the session cookie is only sent over TLS. Default `false`. |
| `ATLAS_ADDR` | No | Listen address. Default `:8080`. |
| `ATLAS_LOG_FORMAT` | No | `text` (default) or `json`. |

\* Provide either `ATLAS_ADMIN_PASSWORD_HASH` or `ATLAS_ADMIN_PASSWORD`. If neither is set, the login is disabled and Atlas logs a warning.

Generate a hash with any bcrypt tool, for example:

```bash
htpasswd -bnBC 10 "" 'your-password' | tr -d ':\n'
```

### Running locally

```bash
export ATLAS_ADMIN_USERNAME=admin@example.com
export ATLAS_ADMIN_PASSWORD='change-me-now'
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
- Sessions are server-side. The browser only holds a random token in an `HttpOnly`, `SameSite=Lax` cookie (`Secure` when `ATLAS_COOKIE_SECURE=true`). Tokens are stored hashed (SHA-256) and sessions expire after 2 hours of inactivity.
- The session ID is rotated on login, which prevents session fixation. Logout invalidates the session on the server.
- Every state-changing request (`POST`, `PUT`, `PATCH`, `DELETE`) requires a CSRF token bound to the session. HTMX sends it in the `X-CSRF-Token` header and forms send it as `csrf_token`.
- `/admin` responses carry a Content-Security-Policy and `frame-ancestors 'none'`, and are not cached.
- Sessions live in memory. Restarting Atlas logs everyone out. Login attempts are not rate-limited yet.

### Tests

```bash
make test
```

## Project Status

Atlas is in its initial development stage.

The architecture and roadmap describe the intended direction of the project, not a claim that all listed capabilities are already implemented.

## License

To be defined.# atlas
