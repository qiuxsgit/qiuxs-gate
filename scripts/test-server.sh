#!/usr/bin/env bash
# Exercise the Linux process controller with disposable fake process and firewall.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work"/{bin,scripts,run}
sed "s|^readonly firewall=.*|readonly firewall=$work/firewall|" "$(dirname "$0")/server.sh" > "$work/scripts/server.sh"
cd "$work"
cat >firewall <<'SH'
#!/usr/bin/env bash
echo "$*" >>events
SH
cat >bin/qiuxs-gate <<'SH'
#!/usr/bin/env bash
case "$1" in
  proxy-port) echo 18080 ;;
  version) echo release ;;
  serve) echo serve >>events; exit 1 ;;
esac
SH
chmod +x bin/qiuxs-gate firewall
if bash scripts/server.sh start; then echo "expected failed start"; exit 1; fi
[[ "$(head -1 events)" == 'nat 18080 172.19.152.90 8090' ]] || { echo 'new instance was not drained';exit 1; }
if grep -q '^unat ' events;then echo 'failed process restored';exit 1;fi
echo 'startup failure stayed drained'
