GO ?= go
export CGO_ENABLED := 0
BUILD = $(GO) build -trimpath -buildvcs=false -ldflags="-s -w"

.PHONY: build check test cross arm-test
build:
	$(BUILD) -o bin/bootstrap ./cmd/bootstrap
	ln -sfn bootstrap bin/chomage

test:
	$(GO) test -count=1 ./...

check: test
	$(GO) vet ./...
	test -z "$$(gofmt -l cmd internal)"

cross:
	GOOS=linux GOARCH=amd64 $(BUILD) -o dist/bootstrap-linux-amd64 ./cmd/bootstrap
	GOOS=linux GOARCH=arm64 $(BUILD) -o dist/bootstrap-linux-arm64 ./cmd/bootstrap
	cd dist && sha256sum bootstrap-linux-*64 > SHA256SUMS

arm-test:
	GOOS=linux GOARCH=arm64 $(GO) test -exec qemu-aarch64-static ./...
