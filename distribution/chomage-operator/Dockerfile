ARG SOURCE=build
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o /operator ./distribution/chomage-operator

# CI supplies binaries compiled with the runner's persistent Go cache.
FROM scratch AS prebuilt
ARG TARGETARCH
COPY --chmod=755 ${TARGETARCH}/operator /operator

FROM ${SOURCE} AS binary
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=binary /operator /operator
ENTRYPOINT ["/operator"]
