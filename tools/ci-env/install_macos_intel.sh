#!/bin/bash
# Installs the current tmux and fish into /usr/local and packs them into $LAYERS/mux. Homebrew has no more binaries for
# Intel, and compiles both with all they need for hours.
set -euo pipefail
dir=$(mktemp -d)
fetch() {
	curl -fsSL --retry 3 -o "$dir/$1" "$2/$1"
	echo "$3  $dir/$1" | shasum -a 256 -c -
}
fetch libevent-2.1.13-stable.tar.gz https://github.com/libevent/libevent/releases/download/release-2.1.13-stable \
	f7e9383b8c0baa81b687e5b5eecc01beefaf1b19b64151d95ed61647fe7a315c
fetch tmux-3.8a.tar.gz https://github.com/tmux/tmux/releases/download/3.8a \
	fabf29af2d69e2760f3d07aed912f281907290a25ec4459e31e4b8cff154d0c9
fetch fish-4.10.0.pkg https://github.com/fish-shell/fish-shell/releases/download/4.10.0 \
	079c9d7b691e316472223af0be9cbb3916aea29d8edba3bdb8fda0f9f51fe21b
python tools/ci-env/layer.py snapshot --out "$RUNNER_TEMP/before-mux.json" /usr/local
build() {
	local folder=$1
	shift
	tar -xzf "$dir/$folder.tar.gz" -C "$dir"
	(
		cd "$dir/$folder"
		./configure "$@" >configure.log
		make -j"$(sysctl -n hw.ncpu)" >make.log 2>&1 || { tail -40 make.log; exit 1; }
		make install >/dev/null
	)
}
build libevent-2.1.13-stable --prefix="$dir/libevent" --disable-shared --disable-openssl --disable-samples
build tmux-3.8a --prefix=/usr/local --disable-utf8proc --disable-jemalloc \
	LIBEVENT_CORE_CFLAGS="-I$dir/libevent/include" LIBEVENT_CORE_LIBS="-L$dir/libevent/lib -levent_core"
sudo installer -pkg "$dir/fish-4.10.0.pkg" -target /
test "$(/usr/local/bin/tmux -V)" = 'tmux 3.8a'
/usr/local/bin/fish --version
python tools/ci-env/layer.py pack --out "$LAYERS/mux" --since "$RUNNER_TEMP/before-mux.json"
