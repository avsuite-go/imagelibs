# GOEXPERIMENT=simd enables Go's vector package. Without it, the libraries use plain Go code.
export GOEXPERIMENT ?= simd
export CGO_ENABLED ?= 0

# "make test M=webp" uses only one module.
ifdef M
PACKAGES := ./$(M)/...
else
PACKAGES := $(shell go list -m -f '{{.Dir}}/...')
endif

.PHONY: build test test-reference bench reference check

build:
	go build $(PACKAGES)

test:
	go vet $(PACKAGES)
	go test $(PACKAGES)

# Compare the libraries with their C versions.
test-reference: reference
	IMAGELIBS_REFERENCE=$(CURDIR)/.reference go test $(PACKAGES)

bench:
	go test -run '^$$' -bench . $(PACKAGES)

# Build the C libraries. This occurs only one time.
reference:
	scripts/reference.sh $(M)

# Check the format and the rules for modules.
check:
	test -z "$$(gofmt -l . | tee /dev/stderr)"
	go run ./tools/cmd/modcheck
