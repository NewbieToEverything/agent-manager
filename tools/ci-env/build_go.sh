#!/bin/bash
# Compiles the dependencies the way the tests do and packs them with the Go toolchain into $LAYERS/go.
set -euo pipefail
go mod download
go vet ./...
go test -run NoSuchTest ./... >/dev/null
# ci.yml runs the race detector on these two.
case "$MACHINE" in
linux-x64) go test -race -run NoSuchTest -coverpkg=./... -coverprofile="$RUNNER_TEMP/coverage.out" -covermode=atomic ./... >/dev/null ;;
macos-arm64) go test -race -run NoSuchTest ./... >/dev/null ;;
esac
python tools/ci-env/layer.py pack --out "$LAYERS/go" --path "$(go env GOROOT)" --path "$(go env GOROOT).complete" \
	--path "$(go env GOMODCACHE)" --path "$(go env GOCACHE)"
