# Atlas. Requiere Go 1.27+. El CSS de Tailwind usa el CLI standalone (sin Node.js).
TAILWIND := bin/tailwindcss
CSS_IN   := internal/api/web/src/input.css
CSS_OUT  := internal/api/web/static/css/app.css

.PHONY: run build test css tailwind-cli nats postgres

# Descarga el CLI standalone de Tailwind v4 (Linux x64). En macOS cambia el archivo a tailwindcss-macos-arm64 o tailwindcss-macos-x64.
tailwind-cli: $(TAILWIND)

$(TAILWIND):
	mkdir -p bin
	curl -sSLo $(TAILWIND) https://github.com/tailwindlabs/tailwindcss/releases/latest/download/tailwindcss-linux-x64
	chmod +x $(TAILWIND)

# Compila el CSS de las plantillas y lo deja en static/css, donde lo embebe el binario.
css: $(TAILWIND)
	$(TAILWIND) -i $(CSS_IN) -o $(CSS_OUT) --minify

run:
	go run .

build: css
	go build -o bin/atlas .

test:
	go test ./...

# Levanta un servidor NATS con JetStream para la cola del rastreador (requiere Docker).
nats:
	docker run --rm -p 4222:4222 nats:2 -js

# PostgreSQL de desarrollo para el estado del rastreo (requiere Docker). Usa el puerto 5433 para no
# chocar con un PostgreSQL local en el 5432. Contraseña solo para desarrollo.
postgres:
	docker run --rm -p 5433:5432 -e POSTGRES_PASSWORD=atlas -e POSTGRES_DB=atlas postgres:16
