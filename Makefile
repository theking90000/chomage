.PHONY: build clean

build:
	mkdir -p bin
	go build -o bin/ ./distribution/...

clean:
	rm -rf bin
