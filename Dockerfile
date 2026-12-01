# Multi-stage Dockerfile for 'arc serve' (Arc v0.2)
FROM golang:1.26-bookworm AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/arc ./cmd/arc

FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates \
      git \
      universal-ctags \
      wget \
      curl \
      unzip \
    && rm -rf /var/lib/apt/lists/*

# Install ast-grep (single static binary) for 30+ language structural AST rules.
ARG AST_GREP_VERSION=0.39.5
RUN ARCH="$(dpkg --print-architecture)" \
    && case "$ARCH" in \
         amd64) SG_ARCH="x86_64-unknown-linux-gnu" ;; \
         arm64) SG_ARCH="aarch64-unknown-linux-gnu" ;; \
         *) SG_ARCH="" ;; \
       esac \
    && if [ -n "$SG_ARCH" ]; then \
         curl -fsSL "https://github.com/ast-grep/ast-grep/releases/download/${AST_GREP_VERSION}/app-${SG_ARCH}.zip" -o /tmp/sg.zip \
         && unzip -q /tmp/sg.zip -d /usr/local/bin \
         && chmod +x /usr/local/bin/ast-grep /usr/local/bin/sg 2>/dev/null || true \
         && rm -f /tmp/sg.zip; \
       fi

RUN useradd -r -u 10001 -m -d /home/arc arc \
    && mkdir -p /data && chown arc:arc /data

COPY --from=builder /out/arc /usr/local/bin/arc

USER arc
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8910

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8910/healthz >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/arc"]
CMD ["serve", "--listen", "0.0.0.0:8910", "--db", "/data/arc.db"]
