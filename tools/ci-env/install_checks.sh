#!/bin/bash
# Installs the programs the lint, security and release-build checks run into ~/checks/bin, and packs them into $LAYERS/checks.
set -euo pipefail
bin=$HOME/checks/bin
mkdir -p "$bin"
fetch() {
	local program=$1 url=$2 sha256=$3 dir
	dir=$(mktemp -d)
	curl -fsSL --retry 3 -o "$dir/archive.tar.gz" "$url"
	echo "$sha256  $dir/archive.tar.gz" | sha256sum -c -
	tar -xzf "$dir/archive.tar.gz" -C "$bin" "$program"
}
github=https://github.com
fetch gitleaks "$github/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_linux_x64.tar.gz" \
	551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
fetch actionlint "$github/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_linux_amd64.tar.gz" \
	8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8
fetch zizmor "$github/zizmorcore/zizmor/releases/download/v1.32.0/zizmor-x86_64-unknown-linux-gnu.tar.gz" \
	bb110cc765eca9cd7efb2e284a956be5974c60027b0970f16397d86208a9957b
fetch goreleaser "$github/goreleaser/goreleaser/releases/download/v2.20.2/goreleaser_Linux_x86_64.tar.gz" \
	f3d24969a7389a46613875711d15a96d8f6ef1553d84c6ace09d69ac1e7d44c0
GOBIN=$bin go install honnef.co/go/tools/cmd/staticcheck@2026.2.2
# The latest one, as the check has always used. The nightly rebuild picks up a new release.
GOBIN=$bin go install golang.org/x/vuln/cmd/govulncheck@latest
python tools/ci-env/layer.py pack --out "$LAYERS/checks" --path "$HOME/checks" --search-path "$HOME/checks/bin"
