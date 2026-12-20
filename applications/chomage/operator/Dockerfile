FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26.11-alpine3.24@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY configuration/intent/ ./configuration/intent/
COPY integrations/flux/source/ ./integrations/flux/source/
COPY applications/chomage/operator/ ./applications/chomage/operator/
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o /operator ./applications/chomage/operator

FROM scratch
COPY --from=build --chmod=0555 /operator /operator
USER 65532:65532
ENTRYPOINT ["/operator"]
