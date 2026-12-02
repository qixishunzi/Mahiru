#!/usr/bin/env bash
# compose-smoke.sh: runs deploy/docker/docker-compose.yml for real (CI).
#   1. SQLite: up, setup wizard over the API, admin login, restart keeps data
#   2. the wizard's PostgreSQL switch: panel exits, Docker starts it again on
#      PostgreSQL, setup + login there, restart keeps data
set -euo pipefail
cd "$(dirname "$0")/../.."
BASE=http://127.0.0.1:1206
DC="docker compose -p mahiru-ci -f deploy/docker/docker-compose.yml -f tests/compose/postgres.override.yml"
PW="Ci-$(openssl rand -hex 12)"

fail() { echo "FAIL: $*" >&2; $DC logs --no-color --tail 80 panel >&2 || true; exit 1; }
ready() {
  for _ in $(seq 1 90); do
    curl -fsS "$BASE/readyz" >/dev/null 2>&1 && return 0
    sleep 2
  done
  fail "panel not ready"
}
post() { curl -sS -H 'Content-Type: application/json' -d "$2" "$BASE/api/v1$1"; }
token() { $DC exec -T panel cat /var/lib/mahiru/setup-token; }
login() {
  post /auth/login "{\"username\":\"ciadmin\",\"password\":\"$PW\"}" | grep -q '"kind":"admin"' || fail "admin login ($1)"
  echo "ok: admin login ($1)"
}
setup() {
  local tok r
  tok="$(token)"
  r="$(post /setup "{\"token\":\"$tok\",\"site_name\":\"CI\",\"public_url\":\"$BASE\",\"admin_username\":\"ciadmin\",\"admin_password\":\"$PW\",\"locale\":\"zh-CN\"}")"
  echo "$r" | grep -q '"data"' || fail "setup: $r"
  echo "ok: setup wizard ($1)"
}
restart_keeps() {
  $DC restart panel >/dev/null
  ready
  login "$1 after restart"
}
trap '$DC down -v >/dev/null 2>&1 || true' EXIT

$DC build -q panel
$DC up -d db panel
ready
echo "ok: up (sqlite)"

# 1. SQLite
setup sqlite
login sqlite
restart_keeps sqlite

# 2. a fresh panel that the wizard switches to PostgreSQL
$DC rm -sf panel >/dev/null
docker volume rm -f mahiru-ci_mahiru-data >/dev/null
$DC up -d panel
ready
tok="$(token)"
r="$(post /setup/database "{\"token\":\"$tok\",\"driver\":\"postgres\",\"host\":\"db\",\"port\":5432,\"user\":\"mahiru\",\"password\":\"ci-only\",\"name\":\"mahiru\",\"sslmode\":\"disable\"}")"
echo "$r" | grep -q '"restart":true' || fail "switch to postgres: $r"
sleep 3
ready
r="$(post /setup/check "{\"token\":\"$tok\"}")"
echo "$r" | grep -q '"database":"postgres"' || fail "after the switch: $r"
echo "ok: wizard switched to postgres and the panel came back"
setup postgres
login postgres
restart_keeps postgres
$DC exec -T db psql -U mahiru -d mahiru -tAc "select username from administrators" | grep -qx ciadmin || fail "admin not in postgres"
echo "ok: admin stored in postgres"
echo "compose smoke: all passed"
