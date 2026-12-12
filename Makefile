.PHONY: build test install uninstall

# go install puts the binary in $GOBIN, else $(go env GOPATH)/bin.
BINDIR := $(or $(shell go env GOBIN),$(shell go env GOPATH)/bin)

build:
	go build -o sesi .

test:
	go vet ./...
	go test ./...

install:
	go install .
	@echo "installed $(BINDIR)/sesi"

uninstall:
	rm -f $(BINDIR)/sesi
