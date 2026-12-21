# syntax=docker/dockerfile:1
#
# Salvanza in a container, for a NAS (Synology, QNAP) or any Docker host: the
# background service (salvanza-svc) runs the Backup Sets on their own
# timetables, and the text window manages it:
#
#     docker exec -it salvanza salvanza-cli tui
#
# Built from the repository root:
#
#     docker buildx build -f packaging/docker/Dockerfile \
#         --platform linux/amd64,linux/arm64 --build-arg VERSION=2.1.0 .
#
# With UI_PASSWORD (or UI_PASSWORD_FILE) set, the same text window is also
# served to a web browser by ttyd, on port 7681 (entrypoint.sh).
#
# Both programs are static (CGO_ENABLED=0) and cross-built on the build
# machine. -tags timetzdata puts the time zone database in the programs:
# TZ=Europe/Paris works without tzdata in the image, and the timetables follow
# the NAS's local time.
# See docs/manual/DOCKER.md.

ARG GO_VERSION=1.25
ARG ALPINE_VERSION=3.22

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine${ALPINE_VERSION} AS build
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
ARG VERSION=dev
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    export CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH"; \
    if [ "$TARGETARCH" = arm ] && [ -n "$TARGETVARIANT" ]; then export GOARM="${TARGETVARIANT#v}"; fi; \
    (cd gui && go build -trimpath -tags service,timetzdata \
        -ldflags "-s -w -X main.appVersion=$VERSION" -o /out/salvanza-svc .); \
    go build -trimpath -tags timetzdata \
        -ldflags "-s -w -X main.version=$VERSION" -o /out/salvanza-cli ./cli

# Alpine rather than an empty image: a shell for docker exec, the CA
# certificates for e-mail notifications, and ttyd for the optional web window.
FROM alpine:${ALPINE_VERSION}
RUN apk add --no-cache ttyd
ARG VERSION=dev
LABEL org.opencontainers.image.title="Salvanza for Proxmox Backup Server" \
      org.opencontainers.image.description="Backup service and text window for Proxmox Backup Server, for NAS and Docker hosts" \
      org.opencontainers.image.source="https://github.com/Salvanza/salvanza_client" \
      org.opencontainers.image.licenses="GPL-3.0" \
      org.opencontainers.image.version="$VERSION"

# The paths of the Linux packages: the text window and the documentation say
# the same thing whether Salvanza is installed or in a container.
COPY --from=build /out/salvanza-svc /usr/libexec/salvanza/salvanza-svc
COPY --from=build /out/salvanza-cli /usr/bin/salvanza-cli
COPY --chmod=0755 packaging/docker/entrypoint.sh /usr/libexec/salvanza/entrypoint.sh

# Tells Salvanza it runs in a container: new Backup Sets start with snapshots
# off (no kernel module can be loaded here), and a hostname Docker picked at
# random brings a warning.
ENV SALVANZA_CONTAINER=1

# Settings, Backup Sets, keys and the API token (root's alone, 0700), and the
# logs the text window shows. Both must outlive the container.
VOLUME ["/var/lib/salvanza", "/var/log/salvanza"]

# The service answers its API (127.0.0.1:18765, inside the container only):
# Container Manager and Container Station show the container as unhealthy
# when it does not.
HEALTHCHECK --interval=1m --timeout=20s --start-period=1m --retries=3 \
    CMD ["salvanza-cli", "tui", "-check"]

# The optional web page (HTTPS, with SALVANZA_WEBUI=on) and text window in a
# browser (only with UI_PASSWORD or UI_PASSWORD_FILE).
EXPOSE 18766 7681

ENTRYPOINT ["/usr/libexec/salvanza/entrypoint.sh"]
CMD ["serve"]
