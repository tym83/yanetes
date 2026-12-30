#!/usr/bin/env bash
# Puts cozypkg, Cozystack's package tool, into a directory:
#
#   cozypkg.sh <directory>
set -euo pipefail

version=v1.8.1
sha256=897233ef0c7d00122d01c0708548a3348c68ee85aed996a9705bd3b4fe5e1fc4
mkdir -p "${1:?say where cozypkg goes}"
cd "$1"
curl -fsSL -o cozypkg.tar.gz "https://github.com/cozystack/cozystack/releases/download/$version/cozypkg-linux-amd64.tar.gz"
echo "$sha256  cozypkg.tar.gz" | sha256sum --check --quiet
tar -xzf cozypkg.tar.gz cozypkg
./cozypkg --version
