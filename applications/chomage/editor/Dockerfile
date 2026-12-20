FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26.11-alpine3.24@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY configuration/ ./configuration/
COPY integrations/gitaccess/ ./integrations/gitaccess/
COPY applications/chomage/editor/ ./applications/chomage/editor/
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o /editor ./applications/chomage/editor

FROM docker.io/library/alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
# OpenSSH looks up the calling UID even with an explicit identity and host file.
RUN apk add --no-cache git openssh-client-default && \
    addgroup -g 65532 editor && adduser -D -H -h /tmp -u 65532 -G editor editor
COPY --from=build --chmod=0555 /editor /editor
ENV HOME=/tmp
USER 65532:65532
ENTRYPOINT ["/editor"]
