FROM --platform=$BUILDPLATFORM node:22.22.2-bookworm-slim AS web
# web/package.json names no package manager, so the pnpm version is fixed here.
RUN corepack enable && corepack prepare pnpm@11.20.0 --activate
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml web/.npmrc ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
ARG RELEASE=
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.release=${RELEASE}" -o /out/agb ./cmd/agb \
 && mkdir -p /out/data

# PostgreSQL-mode runtime (build with --target runtime-pg). The server's backup runs pg_dump, so this image
# carries the PostgreSQL 17 client. The default target below stays the distroless SQLite-mode image.
FROM debian:bookworm-slim AS runtime-pg
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates curl; \
    install -d /usr/share/postgresql-common/pgdg; \
    curl -fsSL -o /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc https://www.postgresql.org/media/keys/ACCC4CF8.asc; \
    . /etc/os-release; \
    echo "deb [signed-by=/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc] https://apt.postgresql.org/pub/repos/apt ${VERSION_CODENAME}-pgdg main" > /etc/apt/sources.list.d/pgdg.list; \
    apt-get update; \
    apt-get install -y --no-install-recommends postgresql-client-17; \
    apt-get purge -y --auto-remove curl; \
    rm -rf /var/lib/apt/lists/*; \
    useradd --uid 65532 --no-create-home --shell /usr/sbin/nologin nonroot
COPY --from=build /out/agb /agb
COPY --from=web /src/web/dist /web
COPY --from=build --chown=65532:65532 /out/data /data
ENV AGB_ADDR=0.0.0.0:3000 \
    AGB_DATA_DIR=/data \
    AGB_WEB_DIR=/web
EXPOSE 3000
VOLUME ["/data"]
USER nonroot
ENTRYPOINT ["/agb", "serve"]

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/agb /agb
COPY --from=web /src/web/dist /web
# A named volume copies this directory's ownership on first use, so the nonroot user can write to it.
COPY --from=build --chown=65532:65532 /out/data /data
ENV AGB_ADDR=0.0.0.0:3000 \
    AGB_DATA_DIR=/data \
    AGB_WEB_DIR=/web
EXPOSE 3000
VOLUME ["/data"]
USER nonroot
ENTRYPOINT ["/agb", "serve"]
