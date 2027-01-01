ARG SOURCE=build
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o /remote-storage ./applications/remote-storage

FROM scratch AS prebuilt
ARG TARGETARCH
COPY --chmod=755 ${TARGETARCH}/remote-storage /remote-storage

FROM ${SOURCE} AS binary
FROM gcr.io/distroless/static-debian13
COPY --from=binary /remote-storage /remote-storage
ENTRYPOINT ["/remote-storage"]
