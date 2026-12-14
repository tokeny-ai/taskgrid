#!/usr/bin/env bash
set -euo pipefail

echo "[oss-guard] Scanning taskgrid open-source repository for private SaaS leakage..."

FORBIDDEN_FILES=(
  "internal/transport/httpserver/eco_ops.go"
  "deploy/docker-compose.saas.yml"
  "deploy/nginx.conf"
  "deploy/.env.saas.example"
)

for f in "${FORBIDDEN_FILES[@]}"; do
  if [ -e "$f" ]; then
    echo "[oss-guard] FAIL: forbidden private SaaS file exists: $f"
    exit 1
  fi
done

if grep -rnE "47\.118\.62\.157|8\.148\.203\.249|172\.24\.20\.|X-Tokeny-Ops-Token|handleInternalOpsSummary|handleEcoBeacon|ecoTelemetryEmitter|HandleSSOCallback|/api/v1/auth/sso/exchange|/api/v1/eco/telemetry|link:\.\./\.\./tokeny-ui|velanave" \
  --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=dist --exclude-dir=docs --exclude="oss-guard.sh" .; then
  echo "[oss-guard] FAIL: detected forbidden private SaaS / internal reference!"
  exit 1
fi

echo "[oss-guard] PASS: zero private SaaS leakage detected."
