#!/usr/bin/env bash
# Run on an Ubuntu 24.04 interview host; dependencies live outside the system Python.
set -euo pipefail
SOURCE=$(cd -- "$(dirname -- "$0")" && pwd)
ENVIRONMENT=${TANK_VENV:-/home/ubuntu/yanetes-tank-venv}
python3 -m venv "$ENVIRONMENT"
# The pinned Tank revision declares pandas<=2.0.3, which has no Python 3.12 wheel.
# Keep an explicit tested dependency set and the documented reader fixes.
"$ENVIRONMENT/bin/pip" install --no-deps -r "$SOURCE/tank-requirements.txt"
"$ENVIRONMENT/bin/python" "$SOURCE/tank_compat.py"
"$ENVIRONMENT/bin/yandex-tank" --version
