#!/bin/sh
# goreleaser post-build hook. Swaps a Windows binary for its SignPath-signed
# copy, but only when it is byte-identical to the binary that was signed.
set -eu
binary=$1
os=$2
arch=$3
if [ "$os" != windows ] || [ -z "${SIGNED_WINDOWS_DIR:-}" ]; then
  exit 0
fi
expected=$(awk -v name="$arch/agent-manager.exe" '$2 == name { print $1 }' "$SIGNED_WINDOWS_DIR/unsigned.sha256")
actual=$(sha256sum "$binary" | cut -d ' ' -f 1)
if [ "$expected" != "$actual" ]; then
  echo "use-signed-windows: $binary ($actual) is not the $arch binary that was signed (${expected:-missing})" >&2
  exit 1
fi
cp "$SIGNED_WINDOWS_DIR/$arch/agent-manager.exe" "$binary"
echo "use-signed-windows: $binary replaced with the signed $arch binary"
