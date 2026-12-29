#!/usr/bin/env bash
# Jenkins only. Each stage shares the same private configuration snapshot.
set -euo pipefail
umask 077

fail() { echo "$*" >&2; exit 1; }
[[ "$RELEASE_TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-[0-9]{8}$ ]] || fail 'RELEASE_TAG 必须为 vX.Y.Z-YYYYMMDD'
[[ "$AEC_VERSION" == latest || "$AEC_VERSION" =~ ^v[1-9][0-9]*$ ]] || fail 'AEC_VERSION 必须为 latest 或 vN'
[[ "$DEPLOY_PATH" =~ ^(/[a-zA-Z0-9_-][a-zA-Z0-9._-]*)+$ ]] || fail 'DEPLOY_PATH 必须为专用绝对目录'
[[ -n "$DEPLOY_HOST" && "$DEPLOY_HOST" != *, ]] || fail '请指定 DEPLOY_HOST'
IFS=, read -r -a hosts <<< "$DEPLOY_HOST"
for host in "${hosts[@]}"; do
  [[ "$host" =~ ^([a-zA-Z_][a-zA-Z0-9_-]*@)?[a-zA-Z0-9][a-zA-Z0-9._-]*$ ]] || fail '无效 SSH 目标，请使用逗号分隔且不加空格'
done
sql="sqls/release/${RELEASE_TAG%-*}.sql"

# Only validated path/tag and fixed commands enter the remote shell.
send_bundle() {
  local host=$1 action=$2
  shift 2
  tar -cf - bin/qiuxs-gate "$@" -C "$GATE_STAGE/config" .env |
    ssh -o BatchMode=yes -o ConnectTimeout=8 "$host" "
      set -eu
      umask 077
      mkdir -p '$DEPLOY_PATH'
      tmp=\$(mktemp -d '$DEPLOY_PATH/.gate-stage.XXXXXXXX')
      trap 'rm -rf -- \"\$tmp\"' EXIT
      cd \"\$tmp\"
      tar -xf -
      chmod 600 .env
      $action
    "
}

case ${1:-} in
  validate)
    head=$(git rev-parse --verify HEAD)
    target=$(git rev-parse --verify "refs/tags/$RELEASE_TAG^{commit}")
    [[ "$head" == "$target" ]] || fail '当前 checkout 与 RELEASE_TAG 不符'
    git diff --quiet HEAD -- || fail '当前 checkout 有未清理的修改'
    ;;
  preflight)
    for host in "${hosts[@]}"; do
      echo "检查 $host 的部署条件"
      ssh -o BatchMode=yes -o ConnectTimeout=8 "$host" "bash -s -- '$DEPLOY_PATH'" <<'REMOTE'
set -euo pipefail
[[ "$(uname -sm)" == 'Linux x86_64' ]] || { echo '需要 Linux amd64'; exit 1; }
for tool in install tar nohup mktemp; do command -v "$tool" >/dev/null; done
[[ -x /mysh/common/functions/firewall.sh ]] || { echo '缺少摘流脚本或不可执行'; exit 1; }
parent=$1
while [[ ! -e "$parent" ]]; do parent=$(dirname "$parent"); done
[[ -d "$parent" && -w "$parent" ]] || { echo '部署目录不可写'; exit 1; }
if [[ -e "$1/bin/qiuxs-gate" ]]; then
  echo '已有秋渡安装，将按滚动更新处理'
elif [[ -d "$1" && -n "$(ls -A "$1")" ]]; then
  echo '目标目录非空且未识别到秋渡，停止首次安装'; exit 1
else
  echo '首次安装，目标目录可用'
fi
REMOTE
    done
    ;;
  pull)
    export PATH="$HOME/.local/bin:$PATH"
    aec-config-pull --url "$AEC_URL" --app "$AEC_APP" --env "$AEC_ENV" \
      --version "$AEC_VERSION" --output "$GATE_STAGE/config" > "$GATE_STAGE/result.json"
    [[ -s "$GATE_STAGE/config/.env" ]] || fail 'AEC 缺少非空 .env'
    node -e '
      const dir = process.env.GATE_STAGE;
      const data = JSON.parse(require("fs").readFileSync(dir + "/result.json","utf8"));
      const want = process.env.AEC_VERSION;
      if (data.output !== dir + "/config" || !/^v[1-9][0-9]*$/.test(data.version) ||
          (want !== "latest" && data.version !== want)) process.exit(1);
      console.log(data.version);
    '
    ;;
  sql)
    tracked=$(git ls-tree --name-only HEAD "$sql")
    if [[ -z "$tracked" ]]; then echo "无 ${sql}，纯代码版本，跳过 SQL"; exit 0; fi
    [[ -f "$sql" && ! -L "$sql" ]] || fail '本次版本 SQL 不可读'
    git diff --quiet HEAD -- "$sql" || fail 'SQL 已偏离发布版本'
    echo "仅在 ${hosts[0]} 执行 $sql"
    send_bundle "${hosts[0]}" "ENV_FILE=\$tmp/.env ./bin/qiuxs-gate execute-sql --file '$sql'" "$sql"
    ;;
  deploy)
    for host in "${hosts[@]}"; do
      echo "部署 $RELEASE_TAG 到 $host"
      send_bundle "$host" "bash scripts/server.sh install '$DEPLOY_PATH' '$RELEASE_TAG'" scripts/server.sh
    done
    ;;
  *) fail '用法：production.sh validate|preflight|pull|sql|deploy' ;;
esac
