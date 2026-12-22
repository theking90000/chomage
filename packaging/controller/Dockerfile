FROM scratch
ARG COMPONENT
COPY --chmod=0555 chomage-${COMPONENT} /operator
USER 65532:65532
ENTRYPOINT ["/operator"]
