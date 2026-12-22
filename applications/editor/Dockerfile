FROM docker.io/library/alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
# OpenSSH looks up the calling UID even with an explicit identity and host file.
RUN apk add --no-cache git openssh-client-default && \
    addgroup -g 65532 editor && adduser -D -H -h /tmp -u 65532 -G editor editor
COPY --chmod=0555 chomage-editor /editor
ENV HOME=/tmp
USER 65532:65532
ENTRYPOINT ["/editor"]
