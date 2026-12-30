#!/usr/bin/env bash
# Builds the handbook and the browser labs into one directory of static files:
#
#   marketplace/labs/build.sh [directory]     (default: _site)
#
# The labs run the project's own scheduler, controllers and services, compiled
# to WebAssembly.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
out=${1:-$root/_site}
mkdir -p "$out"
out=$(cd "$out" && pwd)

(cd "$root/marketplace/site" && go run . -root "$root" -out "$out")
mkdir -p "$out/labs"
cp "$root"/marketplace/labs/web/* "$out/labs/"
cp "$root/marketplace/repos/yanetes/packages/apps/yanetes-lab/logos/yanetes-lab.svg" "$out/labs/logo.svg"
cd "$root"
GOOS=js GOARCH=wasm go build -trimpath -ldflags "-s -w" -o "$out/labs/lab.wasm" ./marketplace/labs/engine
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$out/labs/"
