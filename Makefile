GO ?= go
export CGO_ENABLED := 0
BUILD = $(GO) build -trimpath -buildvcs=false -ldflags="-s -w"

.PHONY: editor operator build check test cross arm-test wireguard-test
build:
	$(BUILD) -o bin/bootstrap ./infrastructure/bootstrap
	ln -sfn bootstrap bin/chomage

editor:
	$(BUILD) -o bin/chomage-editor ./applications/chomage/editor

operator:
	$(BUILD) -o bin/chomage-operator ./applications/chomage/operator

test:
	$(GO) test -count=1 ./...

check: test
	$(GO) vet ./...
	test -z "$$(gofmt -l $$(go list -f '{{range .GoFiles}}{{$$.Dir}}/{{.}} {{end}}{{range .TestGoFiles}}{{$$.Dir}}/{{.}} {{end}}' ./...))"

cross:
	GOOS=linux GOARCH=amd64 $(BUILD) -o dist/bootstrap-linux-amd64 ./infrastructure/bootstrap
	GOOS=linux GOARCH=arm64 $(BUILD) -o dist/bootstrap-linux-arm64 ./infrastructure/bootstrap
	cd dist && sha256sum bootstrap-linux-*64 > SHA256SUMS

arm-test:
	GOOS=linux GOARCH=arm64 $(GO) test -exec qemu-aarch64-static ./...

# A loopback-only network namespace, disposable keys and in-memory TUNs.
wireguard-test:
	mkdir -p .cache
	cd tests/wireguard && $(GO) test -mod=readonly -c -o ../../.cache/wireguard.test .
	bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts \
		--disable-userns --assert-userns-disabled --cap-drop ALL --uid 1000 --gid 1000 \
		--new-session --die-with-parent --clearenv --setenv GOMAXPROCS 2 \
		--ro-bind .cache/wireguard.test /check --dev /dev --proc /proc \
		--size 16777216 --tmpfs /tmp --remount-ro / --chdir /tmp \
		/check -test.v -test.timeout 30s
