ARG SOURCE=build
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o /auto-updater ./applications/auto-updater

FROM scratch AS prebuilt
ARG TARGETARCH
COPY --chmod=755 ${TARGETARCH}/auto-updater /auto-updater

FROM ${SOURCE} AS binary
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=binary /auto-updater /auto-updater
ENTRYPOINT ["/auto-updater"]
