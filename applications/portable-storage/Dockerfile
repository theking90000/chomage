ARG SOURCE=build
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o /portable-storage ./applications/portable-storage

FROM scratch AS prebuilt
ARG TARGETARCH
COPY --chmod=755 ${TARGETARCH}/portable-storage /portable-storage

FROM ${SOURCE} AS binary
FROM restic/restic:0.18.1 AS restic
FROM gcr.io/distroless/static-debian13
COPY --from=restic /usr/bin/restic /usr/bin/restic
COPY --from=binary /portable-storage /portable-storage
ENTRYPOINT ["/portable-storage"]
