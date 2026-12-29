ARG SOURCE=build
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o /git-editor ./applications/git-editor

FROM scratch AS prebuilt
ARG TARGETARCH
COPY --chmod=755 ${TARGETARCH}/git-editor /git-editor

FROM ${SOURCE} AS binary
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=binary /git-editor /git-editor
ENTRYPOINT ["/git-editor"]
