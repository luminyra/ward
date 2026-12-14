# Build from the Luminyra workspace root, so that ward compiles against the
# local libraries listed in go.work rather than published releases:
#
#	make image
#	docker build -f ward/Dockerfile ..        (from the ward directory)
#
# Dockerfile.dockerignore keeps the rest of the workspace out of the context.
FROM golang:1.27.5-trixie AS build

ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
ENV CGO_ENABLED=0

WORKDIR /src
COPY . .
WORKDIR /src/ward
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -o /out/ward ./cmd/ward

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/ward /ward
USER 65532:65532
EXPOSE 8080/tcp 9090/tcp 9100/tcp
ENTRYPOINT ["/ward"]
