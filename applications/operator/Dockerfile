FROM scratch
COPY --chmod=0555 bin/chomage-operator /operator
USER 65532:65532
ENTRYPOINT ["/operator"]
