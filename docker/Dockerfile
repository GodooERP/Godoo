# Godoo container image.
#
# Build context is the repository root (see docker-compose.yaml in this
# directory). Two stages: a Go build stage and a slim Debian runtime stage.

# ---------- build ----------
FROM golang:1.27-bookworm AS build

WORKDIR /app/src

# Cache module downloads before copying the rest of the source tree.
COPY src/go.mod src/go.sum ./
RUN go mod download

COPY src/ ./

# - CGO_ENABLED=0 keeps the runtime image free of libc-linked dependencies.
# - Deliberately no -trimpath: the server resolves internal/addons/*/static
#   via runtime.Caller(0) at boot for SCSS compilation (see
#   internal/assets.DefaultRealDirs). The source tree is kept at the same
#   path (/app/src) in the runtime stage so that resolution still works.
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /app/godoo ./cmd/server

# ---------- runtime ----------
FROM debian:bookworm-slim

# python3 + libsass: used at boot to compile the SCSS asset bundles (the
# same libsass Odoo's ScssStylesheetAsset relies on). Without a Python
# with the `sass` module the server logs a warning and falls back to
# plain CSS.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        python3 \
        python3-pip \
    && pip3 install --no-cache-dir --break-system-packages libsass \
    && rm -rf /var/lib/apt/lists/*

# Addon manifests (./addons, ./internal/addons) and static asset sources
# are read from the working directory at boot; copy them alongside the
# binary, preserving the paths recorded at build time.
WORKDIR /app/src
COPY --from=build /app/src/addons ./addons
COPY --from=build /app/src/internal/addons ./internal/addons
COPY --from=build /app/godoo /app/godoo

RUN useradd --system --uid 10001 --home-dir /app --shell /usr/sbin/nologin godoo \
    && chown -R godoo:godoo /app
USER godoo

EXPOSE 8070

# Godoo reads no environment variables: configuration is CLI flags layered
# over an optional console.conf (CLI > file > defaults). The defaults below
# target the service names in docker-compose.yaml; override `command:` to
# point at a different PostgreSQL / Redis.
ENTRYPOINT ["/app/godoo"]
CMD [ \
    "-d", "godoo_backend", \
    "-p", "8070", \
    "-db_host", "postgres", \
    "-db_port", "5432", \
    "-r", "godoo", \
    "-w", "123", \
    "-redis_host", "redis", \
    "-redis_port", "6379", \
    "-log_level", "info" \
]
