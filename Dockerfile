# BiblioBud container image: a static binary on distroless, non-root,
# with the database on the /data volume. See docs/self-hosting.md.
#
# Every base image is pinned by digest. The build image must be the same
# as the CI container in .github/workflows/ci.yml; CI fails if they differ,
# and its toolchain step ties that image to go.mod.

# Build on the host's platform and cross-compile for the target, so
# multi-platform builds need no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-buildvcs=false
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
# Shown by --version and logged at startup.
ARG VERSION=dev
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
        -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/bibliobud ./cmd/bibliobud \
 && mkdir /out/data

# distroless static: CA certificates (for Open Library over HTTPS), tzdata
# and a nonroot user (65532), no shell.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.source="https://github.com/bibliobud/bibliobud" \
      org.opencontainers.image.description="Self-hosted book tracker" \
      org.opencontainers.image.licenses="AGPL-3.0"
COPY --from=build /out/bibliobud /bibliobud
# Owned by nonroot, so a new named volume mounted here is writable.
COPY --from=build --chown=65532:65532 /out/data /data
ENV BIBLIOBUD_DB=/data/bibliobud.db \
    BIBLIOBUD_ADDR=:8080
VOLUME /data
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/bibliobud"]
