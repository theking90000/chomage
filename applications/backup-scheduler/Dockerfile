ARG SOURCE=build
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o /backup-scheduler ./applications/backup-scheduler

FROM scratch AS prebuilt
ARG TARGETARCH
COPY --chmod=755 ${TARGETARCH}/backup-scheduler /backup-scheduler

FROM ${SOURCE} AS binary
FROM scratch
USER 65532:65532
COPY --from=binary /backup-scheduler /backup-scheduler
ENTRYPOINT ["/backup-scheduler"]
