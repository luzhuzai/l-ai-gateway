#!/bin/sh
# Verify the exact executable before asking it to print its version.
set -eu
binary=${1:-$(command -v envoy || true)}
test -n "$binary" && test -x "$binary" || { echo "Envoy 1.40.2 required" >&2; exit 1; }
case "$(uname -s)-$(uname -m)" in
    Linux-x86_64)  expected=1d64506e25c1844f146162ddb2ece7010fa4e784faddb40a079021491f1f03cc ;;
    Linux-aarch64) expected=b9d6d1e06dd5838a3506de9f4deebad3de9a2ce6cadb87cd76222ca286213baf ;;
    Darwin-arm64)  expected=59cdfc7dde21d3971b4ca9855e8181b133cfc63840c981caa1cb1a1091503de8 ;;
    *) echo "No approved Envoy build for this platform" >&2; exit 1 ;;
esac
if command -v sha256sum >/dev/null; then
    digest=$(sha256sum < "$binary")
else
    digest=$(shasum -a 256 < "$binary")
fi
test "${digest%% *}" = "$expected" || { echo "Envoy SHA-256 mismatch" >&2; exit 1; }
version=$("$binary" --version 2>&1)
case "$version" in
    *'/1.40.2/'*) printf '%s\n' "$version" ;;
    *) echo "Envoy version mismatch" >&2; exit 1 ;;
esac
