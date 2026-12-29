.PHONY: build clean

# Some distributions default to the bundled Go even when go.mod requires a newer one.
export GOTOOLCHAIN ?= auto

build:
	mkdir -p bin
	go build -o bin/ ./cmd/chomage ./distribution/...

clean:
	rm -rf bin
