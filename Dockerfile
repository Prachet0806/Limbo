ARG GO_IMAGE=golang:1.26.12-alpine
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG COMMAND=ledgerbank
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    if [ "$COMMAND" = bench ]; then package=./bench; else package="./cmd/$COMMAND"; fi && \
    CGO_ENABLED=0 go build -trimpath -o /bin/limbo "$package"

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /bin/limbo /bin/limbo
ENTRYPOINT ["/bin/limbo"]
