# eshu-api pre-cutover image: skeleton surface only, no core dispatch yet.
#
# Both stages pin by digest (verified 2026-11-12 via Hub tag API +
# docker buildx imagetools inspect; re-verify with a registry lookup
# when bumping the tag). The build stage is the multi-arch
# golang:1.26.11-bookworm list; the runtime stage is the multi-arch
# distroless static nonroot OCI index.
#
# CGO is required for the tree-sitter parser bindings the coreserve
# closure drags in (package parser); without it the build constraints
# exclude every Go file in those packages. netgo and osusergo keep
# name and user lookups in pure Go, so the static link needs no NSS
# modules at runtime and the binary still runs on distroless/static.
# CGO_CFLAGS pins gnu17 because the vendored parser C uses the
# pre-C23 bsearch (same pin as ci.yml lanes).
FROM golang:1.26.11-bookworm@sha256:dc40a13b61304647ed7e5d581d246b86413dfc29d63c6d018310feb93cd98fc0 AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 CGO_CFLAGS=-std=gnu17 go build -trimpath -tags 'netgo osusergo' -ldflags '-extldflags "-static"' -o /out/eshu-api ./cmd/eshu-api

FROM gcr.io/distroless/static:nonroot@sha256:18f4cc26c9ffa7f20a359298be7deadac5c607c8e03a02b8119f1a5fc2f82c99
COPY --from=build /out/eshu-api /eshu-api
EXPOSE 8080
ENTRYPOINT ["/eshu-api"]
