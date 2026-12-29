#!/bin/bash
# Builds every tmux release the tests run on from source, each into ~/tmux/<version>, and packs them into $LAYERS/mux.
set -euo pipefail
sudo apt-get update
sudo apt-get install -y bison build-essential libevent-dev libncurses-dev pkg-config
# The runner image lacks this library, so the builds carry their own.
mkdir -p "$HOME/tmux/lib"
cp -P "/usr/lib/$(uname -m)-linux-gnu"/libevent-2.1.so.7* "$HOME/tmux/lib"
build() {
	local version=$1 sha256=$2 dir
	dir=$(mktemp -d)
	curl -fsSL --retry 3 -o "$dir/tmux.tgz" "https://github.com/tmux/tmux/releases/download/$version/tmux-$version.tar.gz"
	echo "$sha256  $dir/tmux.tgz" | sha256sum -c -
	tar -xzf "$dir/tmux.tgz" -C "$dir"
	cd "$dir/tmux-$version"
	./configure --prefix="$HOME/tmux/$version" CFLAGS='-O2 -std=gnu17 -Wno-error -Wno-implicit-function-declaration' \
		LDFLAGS="-Wl,-rpath,$HOME/tmux/lib" >configure.log
	make -j"$(nproc)" >make.log 2>&1 || { tail -40 make.log; exit 1; }
	make install >/dev/null
	test "$("$HOME/tmux/$version/bin/tmux" -V)" = "tmux $version"
	! ldd "$HOME/tmux/$version/bin/tmux" | grep libevent-2 | grep -v "$HOME/tmux/lib"
}
build 3.1c 918f7220447bef33a1902d4faff05317afd9db4ae1c9971bef5c787ac6c88386
build 3.2a 551553a4f82beaa8dadc9256800bcc284d7c000081e47aa6ecbb6ff36eacd05f
build 3.3a e4fd347843bd0772c4f48d6dde625b0b109b7a380ff15db21e97c11a4dcdf93f
build 3.4 551ab8dea0bf505c0ad6b7bb35ef567cdde0ccb84357df142c254f35a23e19aa
build 3.5a 16216bd0877170dfcc64157085ba9013610b12b082548c7c9542cc0103198951
build 3.7c 7c60cae9a0e25288e2e24750aafc9e8800fc7fd4555e447e1b29ee4201cfb3bf
build 3.8a fabf29af2d69e2760f3d07aed912f281907290a25ec4459e31e4b8cff154d0c9
cd "$GITHUB_WORKSPACE"
python tools/ci-env/layer.py pack --out "$LAYERS/mux" --path "$HOME/tmux"
