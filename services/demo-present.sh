#!/usr/bin/env bash
# Start the ClearChain judge-facing web application. Run scenario stages from
# the Judge guide so their progress and live evidence stay in the dashboard.
set -e

cd "$(dirname "$0")"

if [ ! -x ./bin/dashboard ]; then
  echo "Dashboard is not built. Run: go build -o bin/ ./cmd/..." >&2
  exit 1
fi

if command -v xdg-open >/dev/null 2>&1; then
  xdg-open http://localhost:8080 >/dev/null 2>&1 || true
fi

exec ./bin/dashboard
