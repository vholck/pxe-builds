# check=skip=InvalidDefaultArgInFrom
# Web pages and JSON API that show a network-boot deployment (UI_ENABLED=1).
# One static Go binary, standard library only. Built by
# .github/workflows/build-ui.yml for linux/amd64 and linux/arm64; by hand:
#   set -a; . ./build.env; set +a; . build-info/settings.sh
#   docker build $(settings_args ui-build/Dockerfile | sed 's/^/--build-arg /') -t local/pxe-ui ui-build
#   docker buildx build --platform linux/amd64,linux/arm64 $(settings_args ui-build/Dockerfile | sed 's/^/--build-arg /') -t <name> ui-build
#
# The builder runs on the build machine's own architecture and cross-compiles
# (Go needs no emulator for that); the final image has no RUN step, so a
# multi-architecture build needs no QEMU either.
# Base image: name:tag@digest from build.env, without a default (build.env
# is its only source; hence the check skipped in the first line)
ARG IMAGE_GO
FROM --platform=$BUILDPLATFORM ${IMAGE_GO} AS build
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
# What built the image, for the record the program writes about itself
# (build-info/ui/build.json in its data directory). Given by the CI workflow.
ARG BUILT_BY_REPOSITORY=unknown
ARG BUILT_BY_COMMIT=unknown
ARG BUILT_BY_RUN="by hand"
WORKDIR /src
COPY go.mod ./
COPY . .
RUN go vet ./... \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION \
      -X main.builtRepository=$BUILT_BY_REPOSITORY -X main.builtCommit=$BUILT_BY_COMMIT \
      -X 'main.builtRun=$BUILT_BY_RUN'" -o /out/pxe-ui . \
 && mkdir -p /out/data

# scratch: the binary is static and needs no shell, CA certificates or time
# zone data (it talks plain HTTP to Matchbox on 127.0.0.1 and shows UTC).
# It starts as root only to give a root-owned /data to PUID:PGID, then
# switches to PUID:PGID before it opens its port or reads the deployment.
FROM scratch
COPY --from=build /out/pxe-ui /pxe-ui
COPY --from=build /out/data /data
EXPOSE 8082
HEALTHCHECK --interval=60s --timeout=5s --start-period=20s CMD ["/pxe-ui", "healthcheck"]
ENTRYPOINT ["/pxe-ui"]
