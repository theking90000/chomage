GO ?= go
export CGO_ENABLED := 0
BUILD = $(GO) build -trimpath -buildvcs=false -ldflags="-s -w"

.PHONY: editor operator extensions network permission updater build check test cross arm-test wireguard-test
build:
	$(BUILD) -o bin/bootstrap ./infrastructure/bootstrap
	ln -sfn bootstrap bin/chomage

operator: source = core/operator
extensions: source = core/extensions
network: source = networking/operator
permission: source = editor/controller
editor updater: source = $@
editor operator extensions network permission updater:
	$(BUILD) -mod=readonly -o bin/chomage-$@ ./applications/$(source)

test:
	$(GO) test -count=1 ./...

check: test
	$(GO) vet ./...
	test -z "$$(gofmt -l $$(go list -f '{{range .GoFiles}}{{$$.Dir}}/{{.}} {{end}}{{range .TestGoFiles}}{{$$.Dir}}/{{.}} {{end}}' ./...))"

cross:
	GOOS=linux GOARCH=amd64 $(BUILD) -o dist/bootstrap-linux-amd64 ./infrastructure/bootstrap
	GOOS=linux GOARCH=arm64 $(BUILD) -o dist/bootstrap-linux-arm64 ./infrastructure/bootstrap
	GOOS=darwin GOARCH=arm64 $(BUILD) -o dist/bootstrap-darwin-arm64 ./infrastructure/bootstrap
	cd dist && shasum -a 256 bootstrap-linux-amd64 bootstrap-linux-arm64 bootstrap-darwin-arm64 > SHA256SUMS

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
