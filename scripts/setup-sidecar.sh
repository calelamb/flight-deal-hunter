#!/usr/bin/env bash
# Creates sidecar/.venv and installs the fast-flights sidecar deps.
set -euo pipefail
cd "$(dirname "$0")/.."

python3 -m venv sidecar/.venv
sidecar/.venv/bin/python -m pip install --upgrade pip
sidecar/.venv/bin/python -m pip install -r sidecar/requirements.txt
sidecar/.venv/bin/python -c "import fast_flights; print('fast-flights ready:', fast_flights.__name__)"
echo "Sidecar ready: sidecar/.venv/bin/python sidecar/fetch.py"
