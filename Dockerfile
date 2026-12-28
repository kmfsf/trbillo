# syntax=docker/dockerfile:1
#
# Trbillo as a container image: one program, one volume at /data. The guide is
# deploy/docker/README.md; .github/workflows/docker.yml tests and publishes it.
#
#   docker build -t trbillo .
#   docker run -d -p 8080:8080 -v trbillo:/data -e TRBILLO_ADMIN_PASSWORD='choose one' trbillo

# Compiled on the builder's own architecture and cross-compiled for the target.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY *.go ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o /out/trbillo .

FROM alpine:3.23
# su-exec: the entrypoint starts as root to take ownership of the volume, which
# platforms mount root-owned, and then runs everything as this user.
RUN apk add --no-cache tzdata su-exec \
 && addgroup -S -g 10001 trbillo \
 && adduser -S -D -H -u 10001 -G trbillo -h /data trbillo \
 && mkdir /data && chown trbillo:trbillo /data
COPY --from=build /out/trbillo /usr/local/bin/
COPY static /usr/local/share/trbillo/static
COPY --chmod=0755 deploy/docker/entrypoint.sh /usr/local/bin/trbilloctl
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD wget -q -O /dev/null "http://127.0.0.1:${PORT:-8080}/healthz" || exit 1
ENTRYPOINT ["trbilloctl"]
