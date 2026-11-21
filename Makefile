# function-preserve-resources
#
# Run `make help` to see the available targets.

GO_VERSION      ?= 1.27.4
GOLANGCI_VERSION ?= v2.15.0

IMAGE           ?= function-preserve-resources
XPKG            ?= ghcr.io/teeverr/function-preserve-resources
VERSION         ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v0.0.0-dev)

# Address the function listens on in development.
DEV_ADDRESS     ?= :9443
EXAMPLE         ?= basic

# Runtime image platform and extra docker build flags, e.g.
# --build-arg GO_IMAGE=... --build-arg BASE_IMAGE=... to use registry mirrors.
PLATFORM          ?= linux/amd64
DOCKER_BUILD_ARGS ?=

# Optional, gitignored, per-developer overrides of the variables above.
-include local.mk

.DEFAULT_GOAL := help

## help: print this help
help:
	@awk '/^## [a-zA-Z0-9_.-]+:/ {sub(/^## /, ""); i = index($$0, ":"); printf "  \033[36m%-22s\033[0m %s\n", substr($$0, 1, i - 1), substr($$0, i + 2)}' $(MAKEFILE_LIST)

## generate: regenerate deepcopy functions and the input CRD
generate:
	go generate ./...

## build: compile the function binary
build:
	go build -o ./function .

## test: run unit tests
test:
	go test -v -cover ./...

## lint: run golangci-lint
lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION) run

## tidy: tidy go.mod and verify it is clean
tidy:
	go mod tidy
	git diff --exit-code go.mod go.sum

## verify-generate: fail if generated files are out of date
verify-generate: generate
	git diff --exit-code input/v1alpha1/zz_generated.deepcopy.go package/input

## reviewable: run every check CI runs; do this before opening a pull request
reviewable: tidy verify-generate lint test

## run: run the function locally without TLS, for `crossplane render`
run:
	go run . --insecure --debug --address=$(DEV_ADDRESS)

## render: render an example against a locally running function; EXAMPLE=basic|annotated|intended
render:
	crossplane render \
		example/$(EXAMPLE)/xr.yaml \
		example/$(EXAMPLE)/composition.yaml \
		example/.dev/functions.yaml \
		--observed-resources=example/$(EXAMPLE)/observed.yaml \
		-r

## image: build the function runtime image
image:
	docker build . --platform=$(PLATFORM) --tag=$(IMAGE) --build-arg GO_VERSION=$(GO_VERSION) $(DOCKER_BUILD_ARGS)

## xpkg: build the Crossplane package, embedding the runtime image
xpkg: image
	crossplane xpkg build \
		--package-root=package/ \
		--embed-runtime-image=$(IMAGE) \
		--package-file=$(IMAGE).xpkg

## push: push the Crossplane package
push:
	crossplane xpkg push --package-files $(IMAGE).xpkg $(XPKG):$(VERSION)

## clean: remove build artifacts
clean:
	rm -f ./function ./$(IMAGE).xpkg

.PHONY: help generate build test lint tidy verify-generate reviewable run render image xpkg push clean
