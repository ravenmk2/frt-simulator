ARG VERSION=dev
FROM node:24-alpine AS ui
WORKDIR /src/web
COPY web/package*.json ./
ARG NPM_REGISTRY=https://registry.npmjs.org
RUN npm ci --no-fund --no-audit --registry="$NPM_REGISTRY"
COPY web/ ./
ARG VERSION
RUN FRT_VERSION="$VERSION" npm run build

FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
ARG GOPROXY=https://proxy.golang.org,direct
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/
COPY --from=ui /src/web/dist/ ./web/dist/
ARG VERSION
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/frt-simulator ./cmd/frt-simulator

FROM alpine:3
WORKDIR /app
RUN mkdir -p /app/data && chown 10001:10001 /app/data
COPY --from=builder /out/frt-simulator /usr/local/bin/frt-simulator
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=20s --timeout=5s --start-period=5s --retries=3 CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["frt-simulator"]
