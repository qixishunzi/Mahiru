# syntax=docker/dockerfile:1
# Multi-stage build: web UI → Go binaries → minimal runtime image. The agent
# binaries handed to servers are built from the Mahiru-Agent version in go.mod.
FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
# git: the Mahiru Xray fork (go.mod replace) and the agent module are fetched
# straight from GitHub (the fork's module path differs from its repository, so
# the public proxy cannot serve it). go.sum pins their content either way.
RUN apk add --no-cache git
ENV GONOPROXY=github.com/qixishunzi GONOSUMDB=github.com/qixishunzi
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=docker
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X mahiru/internal/version.Version=${VERSION}" -o /out/mahiru-panel ./cmd/mahiru-panel \
 && AV=$(go list -m -f '{{.Version}}' github.com/qixishunzi/Mahiru-Agent) \
 && for arch in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w -X github.com/qixishunzi/Mahiru-Agent/version.Version=$AV" -o /out/agent/mahiru-agent-linux-$arch github.com/qixishunzi/Mahiru-Agent/cmd/mahiru-agent; done \
 && echo "$AV" > /out/agent/VERSION

FROM alpine:3
RUN apk add --no-cache ca-certificates tzdata postgresql-client && adduser -D -H -u 10001 mahiru \
 && mkdir -p /var/lib/mahiru /etc/mahiru && chown mahiru /var/lib/mahiru
COPY --from=build /out/mahiru-panel /usr/local/bin/mahiru-panel
COPY --from=build /out/agent/ /usr/share/mahiru/agent-binaries/
ENV MAHIRU_DATA_DIR=/var/lib/mahiru MAHIRU_LISTEN=:1206 MAHIRU_AGENT_BINARY_DIR=/usr/share/mahiru/agent-binaries
USER mahiru
EXPOSE 1206
VOLUME ["/var/lib/mahiru"]
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD sh -c '\
  port="${MAHIRU_LISTEN##*:}"; port="${port:-1206}"; \
  host="${MAHIRU_LISTEN%:*}"; \
  case "$host" in "[::1]"|"::1") target="[::1]" ;; *) target="127.0.0.1" ;; esac; \
  if [ -n "${MAHIRU_TLS_CERT:-}" ]; then \
    wget -qO- --no-check-certificate "https://${target}:${port}/readyz" >/dev/null || exit 1; \
  else \
    wget -qO- "http://${target}:${port}/readyz" >/dev/null || exit 1; \
  fi'
ENTRYPOINT ["/usr/local/bin/mahiru-panel"]
CMD ["serve", "--config", "/etc/mahiru/panel.yaml"]
