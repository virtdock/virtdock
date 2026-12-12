# syntax=docker/dockerfile:1

# The virtdock server: one static binary with the web UI embedded, on
# distroless. Multi-arch without emulation: the Node and Go stages run on the
# build machine and Go cross-compiles for the target.
#
#   docker build --build-arg VERSION=1.2.3 -t virtdock .

ARG GO_VERSION=1.27.5

FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/build ./web/build
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/virtdock ./cmd/virtdock
# virtdock-node, which virtdock serves to the nodes it sets up, for both CPUs.
RUN for arch in amd64 arm64; do \
      CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/virtdock-node_linux_$arch ./cmd/virtdock-node || exit 1; \
    done
# Created here because the runtime image has no shell: a volume mounted on
# /data starts out with this owner, so the nonroot user can write to it.
RUN mkdir -p /out/data

# Static binary, no shell. SSH is implemented in Go, so no ssh client is needed.
FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.title="virtdock" \
      org.opencontainers.image.description="Web UI for libvirt/KVM hosts" \
      org.opencontainers.image.source="https://github.com/virtdock/virtdock" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/virtdock /out/virtdock-node_linux_amd64 /out/virtdock-node_linux_arm64 /usr/local/bin/
COPY --from=build --chown=65532:65532 /out/data /data
ENV VIRTDOCK_LISTEN=:8080 \
    VIRTDOCK_CONFIG=/etc/virtdock/virtdock.yaml \
    VIRTDOCK_DATA_DIR=/data \
    HOME=/data
VOLUME /data
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/virtdock"]
