.PHONY: build clean

# Some distributions default to the bundled Go even when go.mod requires a newer one.
export GOTOOLCHAIN ?= auto
TARGETS ?= ./cmd/... ./distribution/... $(if $(wildcard applications/*/*.go),./applications/...)

build:
	mkdir -p bin
	go build -o bin/ $(TARGETS)

clean:
	rm -rf bin
