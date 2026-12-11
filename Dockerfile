# eshu-api pre-cutover image: skeleton surface only, no core dispatch yet.
#
# Both stages pin by digest (verified 2026-12-10 via Hub tag API +
# docker buildx imagetools inspect; re-verify with a registry lookup
# when bumping the tag). The build stage is the multi-arch
# golang:1.26.12-bookworm list; the runtime stage is the multi-arch
# distroless static nonroot OCI index.
#
# The build stage always runs on the builder's own platform and
# cross-compiles for the target one, so no compile runs under emulation
# (the emulated arm64 go build took 2320 s against 281 s native on the
# release runner). A cross build installs the target's GNU compiler and
# libc; a native build installs nothing. Both pick the compiler by
# target triplet, in either direction between amd64 and arm64. Needs
# BuildKit, which supplies the platform ARGs. The cross packages are not
# version-pinned: they come from the pinned base's Debian release.
#
# The target libc is the multiarch libc6-dev:$TARGETARCH, the same
# patched package the native build links, not libc6-dev-*-cross, which
# bookworm never patches (2.36-8cross1). Versions match today; after a
# Debian update the cross build takes the newer apt candidate while the
# native build keeps the base digest's libc until the digest is bumped. The cross compiler searches the -cross directory
# first, so the compile step proves each static glibc file resolves to
# libc6-dev:$TARGETARCH and stops the build otherwise.
#
# CGO is required for the tree-sitter parser bindings the coreserve
# closure drags in (package parser); without it the build constraints
# exclude every Go file in those packages. netgo and osusergo keep
# name and user lookups in pure Go, so the static link needs no NSS
# modules at runtime and the binary still runs on distroless/static.
# CGO_CFLAGS pins gnu17 because the vendored parser C uses the
# pre-C23 bsearch (same pin as ci.yml lanes).
FROM --platform=$BUILDPLATFORM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
# Declared after the module download so every target shares that layer.
ARG BUILDARCH
ARG TARGETOS
ARG TARGETARCH
RUN set -eu; \
    if [ "$TARGETARCH" != "$BUILDARCH" ]; then \
      case "$TARGETARCH" in \
        amd64) gcc=gcc-x86-64-linux-gnu ;; \
        arm64) gcc=gcc-aarch64-linux-gnu ;; \
        *) echo "unsupported TARGETARCH: $TARGETARCH" >&2; exit 1 ;; \
      esac; \
      dpkg --add-architecture "$TARGETARCH"; \
      apt-get update -qq; \
      apt-get install -y -qq --no-install-recommends "$gcc" "libc6-dev:$TARGETARCH"; \
      rm -rf /var/lib/apt/lists/*; \
    fi
COPY . .
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) cc=x86_64-linux-gnu-gcc ;; \
      arm64) cc=aarch64-linux-gnu-gcc ;; \
      *) echo "unsupported TARGETARCH: $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    for file in crt1.o crti.o crtn.o libc.a libm.a libpthread.a libdl.a libresolv.a librt.a; do \
      path=$(readlink -f "$("$cc" -print-file-name="$file")"); \
      owner=$(dpkg -S "$path") || { echo "$file resolves to $path, owned by no package" >&2; exit 1; }; \
      owner=${owner%%: *}; \
      if [ "$owner" != "libc6-dev:$TARGETARCH" ]; then \
        echo "$file resolves to $path from $owner, want libc6-dev:$TARGETARCH" >&2; exit 1; \
      fi; \
    done; \
    echo "static glibc: libc6-dev:$TARGETARCH $(dpkg-query -W -f='${Version}' "libc6-dev:$TARGETARCH")"; \
    GOOS="$TARGETOS" GOARCH="$TARGETARCH" CC="$cc" CGO_ENABLED=1 CGO_CFLAGS=-std=gnu17 go build -trimpath -tags 'netgo osusergo' -ldflags '-extldflags "-static"' -o /out/eshu-api ./cmd/eshu-api

FROM gcr.io/distroless/static:nonroot@sha256:18f4cc26c9ffa7f20a359298be7deadac5c607c8e03a02b8119f1a5fc2f82c99
COPY --from=build /out/eshu-api /eshu-api
EXPOSE 8080
ENTRYPOINT ["/eshu-api"]
