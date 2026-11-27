.PHONY: build test vet run hunt serve setup-sidecar

build:
	go build -o flight-hunter ./cmd/flight-hunter

test:
	go test ./...

vet:
	go vet ./...

setup-sidecar:
	./scripts/setup-sidecar.sh

hunt: build
	./flight-hunter hunt

serve: build
	./flight-hunter serve

run: serve
