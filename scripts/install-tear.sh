#!/usr/bin/env bash
# Installs the Tear CLI that `go test` needs, as tear in the given directory
# (default ~/.local/bin). Bazel downloads its own copy. tools/tear.bzl pins the
# version and the checksums for both.
set -euo pipefail

pins="$(dirname "${BASH_SOURCE[0]}")/../tools/tear.bzl"
dir="${1:-$HOME/.local/bin}"

case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) printf 'No Tear release for %s\n' "$(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
	x86_64) arch=x64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) printf 'No Tear release for %s\n' "$(uname -m)" >&2; exit 1 ;;
esac

version="$(sed -n 's/^_VERSION = "\(.*\)"$/\1/p' "$pins")"
want="$(sed -n "s/^ *\"$os-$arch\": \"sha512-\(.*\)\",\$/\1/p" "$pins")"
if [[ "$("$dir/tear" --version 2>/dev/null || true)" == *"$version"* ]]; then
	exit 0
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
curl -fsSL "https://registry.npmjs.org/@anomaly/tear-cli-$os-$arch/-/tear-cli-$os-$arch-$version.tgz" -o "$tmp/tear.tgz"
if [[ -z "$want" || "$(openssl dgst -sha512 -binary "$tmp/tear.tgz" | openssl base64 -A)" != "$want" ]]; then
	printf 'Tear checksum verification failed.\n' >&2
	exit 1
fi
tar -xzf "$tmp/tear.tgz" -C "$tmp"
mkdir -p "$dir"
install -m 0755 "$tmp/package/bin/tear" "$dir/tear"
