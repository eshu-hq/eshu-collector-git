# Standalone multi-arch static CGO image for eshu-collector-git-satellite.
# Cross-compiles tree-sitter C/C++ grammars with tonistiigi/xx + clang/lld
# so linux/amd64 and linux/arm64 build natively without QEMU emulation.
#
#   docker run --rm IMAGE version --json
#   docker run --rm -i IMAGE collect < request.json
#   docker run --rm -v "$PWD/seed:/component" IMAGE seed --dest /component

FROM --platform=$BUILDPLATFORM tonistiigi/xx:1.5.0@sha256:0c6a569797744e45955f39d4f7538ac344bfb7ebf0a54006a0a4297b153ccf0f AS xx

FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine@sha256:e48d0fb2a2d1aa6959b08cc4424ac6ec0f166af3812b6beec13b56dfc401c674 AS build
COPY --from=xx / /

RUN apk add --no-cache clang lld

ARG TARGETPLATFORM
ARG VERSION=0.3.0
RUN xx-apk add --no-cache musl-dev gcc g++

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

RUN CGO_ENABLED=1 \
    CGO_CFLAGS="-O2 -g -std=gnu17" \
    xx-go build \
      -trimpath \
      -buildvcs=false \
      -ldflags="-s -w -buildid= -extldflags '-static' -X github.com/eshu-hq/eshu-collector-git/internal/satellite.BuildVersion=${VERSION}" \
      -o /out/eshu-collector-git-satellite \
      ./cmd/eshu-collector-git-satellite && \
    xx-verify --static /out/eshu-collector-git-satellite

FROM alpine:3.21@sha256:48b0309ca019d89d40f670aa1bc06e426dc0931948452e8491e3d65087abc07d
RUN apk add --no-cache git ca-certificates openssh-client && \
    addgroup -g 65532 -S nonroot && \
    adduser -u 65532 -S -G nonroot nonroot
COPY --from=build /out/eshu-collector-git-satellite /usr/local/bin/eshu-collector-git-satellite
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/eshu-collector-git-satellite"]
CMD ["collect"]
