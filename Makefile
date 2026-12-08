# Atlas. Requires Go 1.27+. The Tailwind CSS uses the standalone CLI (no Node.js).
TAILWIND := bin/tailwindcss
CSS_IN   := internal/api/web/src/input.css
CSS_OUT  := internal/api/web/static/css/app.css

.PHONY: run build test css tailwind-cli nats postgres

# Downloads the standalone Tailwind v4 CLI (Linux x64). On macOS, change the file to tailwindcss-macos-arm64 or tailwindcss-macos-x64.
tailwind-cli: $(TAILWIND)

$(TAILWIND):
	mkdir -p bin
	curl -sSLo $(TAILWIND) https://github.com/tailwindlabs/tailwindcss/releases/latest/download/tailwindcss-linux-x64
	chmod +x $(TAILWIND)

# Compiles the template CSS into static/css, where the binary embeds it.
css: $(TAILWIND)
	$(TAILWIND) -i $(CSS_IN) -o $(CSS_OUT) --minify

run:
	go run .

build: css
	go build -o bin/atlas .

test:
	go test ./...

# Starts a NATS server with JetStream for the crawler queue (requires Docker).
nats:
	docker run --rm -p 4222:4222 nats:2 -js

# Development PostgreSQL for the crawl state (requires Docker). It uses port 5433 so it does not
# clash with a local PostgreSQL on 5432. The password is for development only.
postgres:
	docker run --rm -p 5433:5432 -e POSTGRES_PASSWORD=atlas -e POSTGRES_DB=atlas postgres:16
