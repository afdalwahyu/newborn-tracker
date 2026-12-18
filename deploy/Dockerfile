# Build the tracker binary, then ship it on a minimal runtime image.
#
# The service is pure Go (modernc.org/sqlite = no cgo), so the runtime image needs
# nothing but the binary, tzdata and a CA bundle for future outbound calls.

FROM golang:1.25-alpine AS build

WORKDIR /src
# Dependencies first so source edits do not bust the module cache layer.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# The version comes from the VERSION file copied into the build context.
# GOMAXPROCS=2 keeps the build inside a 2 vCPU / 2 GB VPS.
RUN CGO_ENABLED=0 GOMAXPROCS=2 go build \
      -trimpath \
      -ldflags "-s -w -X main.Version=$(cat VERSION)" \
      -o /out/newborn ./cmd/newborn

FROM alpine:3.20

RUN apk add --no-cache tzdata ca-certificates \
 && mkdir -p /data /backup \
 && chmod 700 /data /backup

COPY --from=build /out/newborn /app/newborn

ENV NEWBORN_DB_PATH=/data/newborn.db \
    NEWBORN_BACKUP_DIR=/backup \
    NEWBORN_TZ=Asia/Jakarta \
    NEWBORN_HTTP_ADDR=127.0.0.1:8899

EXPOSE 8899

# Exec form: the timer/scheduler sends SIGTERM straight to the process, and the
# container healthcheck calls the same binary so a broken DB fails the container.
HEALTHCHECK --interval=60s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/app/newborn", "healthcheck"]

ENTRYPOINT ["/app/newborn"]
CMD ["serve"]
