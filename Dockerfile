# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
ARG TARGETOS=linux
ARG TARGETARCH=arm64
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags='-s -w' -o /out/autoscale ./cmd/autoscale \
 && mkdir -p /out/data

# distroless static ships CA certificates, /usr/share/zoneinfo and the nonroot user.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/autoscale /usr/local/bin/autoscale
# A fresh named volume inherits this ownership, so /data stays writable for nonroot.
COPY --from=build --chown=65532:65532 /out/data /data
ENV DATA_DIR=/data
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/autoscale"]
