FROM node:24-alpine AS web-builder
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm run build

FROM golang:1.25.13-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /relay ./cmd/server

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && addgroup -S relay && adduser -S -G relay relay
WORKDIR /app
COPY --from=go-builder /relay /app/relay
COPY --from=web-builder /src/web/dist /app/web/dist
USER relay
EXPOSE 12568
ENV WEB_DIST_DIR=/app/web/dist
ENTRYPOINT ["/app/relay"]
