# syntax=docker/dockerfile:1.7

FROM node:26-alpine AS frontend-build
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.26-alpine AS backend-build
WORKDIR /src/backend
COPY VERSION /src/VERSION
COPY scripts/check-version.sh /src/check-version.sh
COPY backend/go.mod ./
RUN go mod download
COPY backend/ ./
RUN VERSION="$(sh /src/check-version.sh /src/VERSION)" \
    && CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/easy-media-share \
    ./cmd/server

FROM alpine:3.23
RUN apk add --no-cache ca-certificates \
    && addgroup -g 10001 -S app \
    && adduser -u 10001 -S -G app app \
    && mkdir -p /app/public /data \
    && chown -R app:app /app /data

WORKDIR /app
COPY --from=backend-build /out/easy-media-share /app/easy-media-share
COPY --from=frontend-build /src/frontend/dist/ /app/public/

ENV ADDR=:8080 \
    FRONTEND_DIR=/app/public \
    DATABASE_PATH=/data/app.db \
    UPLOAD_DIR=/data/uploads

USER app
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/app/easy-media-share"]
