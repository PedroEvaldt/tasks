# Build stage: a static binary with every asset embedded.
FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/trilhas ./cmd/trilhas

# Runtime stage: unprivileged user, CA certificates for the oEmbed and Discord calls.
FROM alpine:3.22

RUN apk add --no-cache ca-certificates \
    && adduser -D -H -u 10001 trilhas \
    && mkdir -p /data/files && chown trilhas:trilhas /data/files
COPY --from=builder /out/trilhas /usr/local/bin/trilhas
# Uploaded files; compose mounts a volume here (owned by trilhas on creation).
ENV FILES_DIR=/data/files

USER trilhas
EXPOSE 8080 8081
HEALTHCHECK --interval=30s --timeout=3s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["trilhas"]
CMD ["serve"]
