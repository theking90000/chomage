FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o /operator ./distribution/chomage-operator

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /operator /operator
ENTRYPOINT ["/operator"]
