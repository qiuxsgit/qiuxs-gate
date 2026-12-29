#!/usr/bin/env bash
# No network: substitute the Jenkins checkout, AEC pull and target SSH transport.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GATE_STAGE="$work/stage" DEPLOY_HOST="app@web1,app@web2" DEPLOY_PATH=/web/deploy/qiuxs_gateway
export RELEASE_TAG=v0.0.1-20261229 AEC_VERSION=latest AEC_TOKEN=simulated
export AEC_APP=qiuxs-gate AEC_ENV=prod AEC_URL=https://aec.example.test
export PATH="$work:$PATH" LOG="$work/trace" HOME="$work"
mkdir -p "$GATE_STAGE" "$work/sqls/release" "$work/scripts" "$work/bin"
cp "$repo/scripts/server.sh" "$work/scripts/"
cp "$repo/sqls/release/v0.0.1.sql" "$work/sqls/release/"
cd "$work"
cat > git <<'SH'
#!/bin/bash
case $1 in
rev-parse) echo abc ;;
ls-tree) [[ -f "$4" ]] && echo "$4"; exit 0 ;;
diff) exit 0 ;;
*) exit 1;;
esac
SH
cat > aec-config-pull <<'SH'
#!/bin/bash
set -eu
echo pull >> "$LOG"
[[ "$AEC_TOKEN" == simulated ]]
while [[ "$1" != --output ]];do shift;done
mkdir "$2"
printf 'DB_HOST=localhost\nDB_USER=gate\nDB_NAME=qiuxs_gate\n' > "$2/.env"
printf '{"output":"%s","version":"v5","fileCount":1}\n' "$2"
SH
cat > ssh <<'SH'
#!/bin/bash
set -eu
if [[ "$*" == *"bash -s --"* ]]; then
  bash -n
else
  tar -tf - >/dev/null
fi
echo "$*" >> "$LOG"
if [[ "${FAIL_FIRST:-}" == yes && "$*" == *web1* ]]; then exit 43; fi
SH
chmod +x git aec-config-pull ssh
touch bin/qiuxs-gate
pipeline(){ bash "$repo/scripts/production.sh" "$1"; }
pipeline validate
pipeline preflight
[[ $(grep -c web1 "$LOG") == 1 && $(grep -c web2 "$LOG") == 1 ]]
: > "$LOG"
pipeline pull
pipeline sql
pipeline deploy
[[ $(grep -c pull "$LOG") == 1 && $(grep -c web1 "$LOG") == 2 && $(grep -c web2 "$LOG") == 1 ]]
[[ $(sed -n '2p' "$LOG") == *web1* ]]
: > "$LOG"
RELEASE_TAG=v0.0.2-20261229 pipeline sql
[[ ! -s "$LOG" ]]
if RELEASE_TAG=master pipeline validate; then exit 1; fi
if DEPLOY_HOST='bad;name' pipeline validate; then exit 1; fi
if DEPLOY_PATH='/../etc' pipeline validate; then exit 1; fi
if FAIL_FIRST=yes pipeline deploy; then exit 1; fi
! grep -q web2 "$LOG" || exit 1
echo "pipeline checks passed"
