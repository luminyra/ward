FROM golang:1.27.5-trixie AS build

WORKDIR /src/ward
ENV GOWORK=off
ENV CGO_ENABLED=0

COPY go.mod go.sum ./
RUN go mod download
COPY api ./api
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
RUN go build -mod=readonly -trimpath -o /out/ward ./cmd/ward

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/ward /ward
USER 65532:65532
EXPOSE 8080/tcp 9090/tcp
ENTRYPOINT ["/ward"]
