# Multi-Stage Zero-CGO Single-Binary Community Edition Dockerfile
FROM node:22-alpine AS web-builder
WORKDIR /build/web
RUN corepack enable && corepack prepare pnpm@12 --activate
COPY web/package.json web/pnpm-workspace.yaml web/pnpm-lock.yaml* ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm run typecheck && pnpm run build

FROM golang:1.26-alpine AS go-builder
RUN apk add --no-cache ca-certificates
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN rm -rf ./cmd/taskgrid/webui/dist
COPY --from=web-builder /build/cmd/taskgrid/webui/dist ./cmd/taskgrid/webui/dist
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -tags timetzdata -trimpath -ldflags="-s -w" -o /out/taskgrid ./cmd/taskgrid

FROM scratch
COPY --from=go-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=go-builder /out/taskgrid /taskgrid
USER 65532:65532
EXPOSE 8096
ENV TKG_MODE=standalone TKG_ADDR=0.0.0.0:8096 TKG_DATA_DIR=/app/data TKG_DB_DRIVER=sqlite
ENTRYPOINT ["/taskgrid"]
