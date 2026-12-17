# syntax=docker/dockerfile:1
FROM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY deploy/orbstack/init-bucket.go deploy/orbstack/
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/api ./cmd/load-voron-fixture ./cmd/migrate ./cmd/reconcile-objects ./cmd/verify-knowledge-snapshot ./cmd/worker \
    && CGO_ENABLED=0 go build -trimpath -o /out/init-bucket ./deploy/orbstack

FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f AS go-service
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-build /out/ /usr/local/bin/
COPY db/migrations/ db/migrations/
COPY data/ data/
COPY eval/ eval/
USER 65534:65534
CMD ["/usr/local/bin/api"]

FROM node:26.13.0-bookworm-slim@sha256:add5c17c14752c54d2f3d519ec46a3815684d41c33f198bcb09fb998f7dcbf68 AS pi-build
WORKDIR /app
COPY services/agent-runtime/package*.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY services/agent-runtime/tsconfig*.json ./
COPY services/agent-runtime/src/ src/
RUN npm run build && npm prune --omit=dev --ignore-scripts --no-audit --no-fund

FROM node:26.13.0-bookworm-slim@sha256:add5c17c14752c54d2f3d519ec46a3815684d41c33f198bcb09fb998f7dcbf68 AS pi-fixture
WORKDIR /app
ENV NODE_ENV=production
COPY --from=pi-build /app/package.json ./
COPY --from=pi-build /app/dist/ dist/
COPY --from=pi-build /app/node_modules/ node_modules/
USER node
CMD ["node", "dist/fixture-server.js"]

FROM pi-fixture AS pi-runtime
CMD ["node", "dist/server.js"]

FROM ghcr.io/astral-sh/uv:0.13.6@sha256:af22a52f5eafef3d78e551599d405c02df61919d18028f0cea8eda93bc9986d0 AS uv
FROM python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016 AS python-base
WORKDIR /app
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
COPY --from=uv /uv /usr/local/bin/uv
COPY services/ai/pyproject.toml services/ai/uv.lock ./
CMD ["python", "-m", "uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "18090"]

FROM python-base AS python-lite
RUN uv export --frozen --no-dev --no-emit-project -o /tmp/requirements.txt \
    && uv pip sync --system --no-cache --require-hashes /tmp/requirements.txt \
    && rm -rf /root/.cache/uv /tmp/requirements.txt
COPY services/ai/app/ app/
USER 65534:65534

FROM python-base AS python-models
RUN apt-get update \
    && apt-get install -y --no-install-recommends libgomp1 libgl1 libglib2.0-0 \
    && rm -rf /var/lib/apt/lists/*
RUN uv export --frozen --no-dev --no-emit-project --extra models --emit-index-url -o /tmp/requirements.txt \
    && uv pip sync --system --no-cache --require-hashes --index-strategy unsafe-first-match /tmp/requirements.txt \
    && rm -rf /root/.cache/uv /tmp/requirements.txt
COPY services/ai/app/ app/
USER 65534:65534

FROM node:26.13.0-bookworm-slim@sha256:add5c17c14752c54d2f3d519ec46a3815684d41c33f198bcb09fb998f7dcbf68 AS web-build
WORKDIR /src/apps/web
COPY apps/web/package*.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY api/openapi.yaml /src/api/openapi.yaml
COPY apps/web/ ./
ARG VITE_DEMO_MODE=false
RUN VITE_DEMO_MODE="$VITE_DEMO_MODE" npm run build

FROM nginxinc/nginx-unprivileged:1.28-alpine@sha256:7377697a821c131a924a7105fafbe7414db4e9fcc77a6f08f776f33f141ec3f8 AS web
COPY deploy/orbstack/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=web-build /src/apps/web/dist/ /usr/share/nginx/html/

FROM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS minio-build
RUN CGO_ENABLED=0 GOBIN=/out go install github.com/minio/minio@RELEASE.2025-10-15T17-29-55Z

FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f AS minio-service
RUN mkdir -p /data && chown 65534:65534 /data
COPY --from=minio-build /out/minio /usr/local/bin/minio
USER 65534:65534
ENTRYPOINT ["/usr/local/bin/minio"]
