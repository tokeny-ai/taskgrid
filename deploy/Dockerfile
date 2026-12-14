# Multi-Stage Zero-CGO Single-Binary Production Dockerfile (D08 v1.1.0 §5.3.4)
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
    go build -tags timetzdata -trimpath -ldflags="-s -w" -o /out/taskgrid ./cmd/taskgrid && \
    test $(stat -c%s /out/taskgrid) -le 19922944

FROM scratch
COPY --from=go-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=go-builder /out/taskgrid /taskgrid
USER 65532:65532
EXPOSE 8096
ENTRYPOINT ["/taskgrid"]
