# Stage 1: Build React 19 + Tailwind v4 frontend
FROM node:22-alpine AS web-builder
WORKDIR /web
COPY web/package.json web/package-lock.json* ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build pure-Go pulsegrid-server with go:embed frontend
FROM golang:1.23-alpine AS go-builder
WORKDIR /src
ARG VERSION=v0.1.0-phase1
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN rm -rf internal/webui/dist && mkdir -p internal/webui/dist
COPY --from=web-builder /web/dist/ internal/webui/dist/
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w -X github.com/pulsegrid/pulsegrid/internal/version.Version=${VERSION}" \
    -o /out/pulsegrid-server ./cmd/pulsegrid-server

# Stage 3: Minimal runtime image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/pulsegrid-server /usr/local/bin/pulsegrid-server
VOLUME ["/data"]
ENV PG_DATA_DIR=/data
ENV PG_LISTEN_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pulsegrid-server"]
