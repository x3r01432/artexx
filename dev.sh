#!/usr/bin/env bash
# Development mode: backend (:8787) + traffic proxy (:8788) and frontend next dev (:5173) run together.
# The front-end/api is transferred to the back-end; Ctrl-C exits together.
#
# For the single binary (front-end embedded) method, see the "Single Binary" section of README. Do not use this script.
set -euo pipefail
cd "$(dirname "$0")"

# shellcheck source=scripts/deploy-lib.sh
. ./scripts/deploy-lib.sh

# When exiting, end all child processes in this process group (backend + frontend).
cleanup() { kill 0 2>/dev/null || true; }
trap cleanup EXIT INT TERM

# Backend (normal go run, no front-end embedded); the number of concurrent work agents is configured in "System Settings".
go run ./cmd/artex -addr :8787 -proxy 127.0.0.1:8788 &

# Front-end hot update (Vite/Next dev server, /api reverse generation: 8787).
( cd web && npm run dev ) &

echo "$(msg '[dev] Backend :8787 / Proxy :8788 / Frontend http://localhost:5173 (Ctrl-C to exit)' '[dev] Backend :8787 / Proxy :8788 / Frontend http://localhost:5173 (Ctrl-C to exit)')"
wait
