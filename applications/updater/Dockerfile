FROM docker.io/library/alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
COPY --chmod=0555 chomage-updater /updater
USER 65532:65532
ENTRYPOINT ["/updater"]
