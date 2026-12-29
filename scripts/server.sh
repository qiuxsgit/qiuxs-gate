#!/usr/bin/env bash
# Linux. Run from the deployed scripts directory, or from a private staging tree.
set -euo pipefail
umask 077
readonly firewall=/mysh/common/functions/firewall.sh
readonly blackhole=172.19.152.90
readonly blackhole_port=8090
src=$(cd "$(dirname "$0")/.." && pwd)
root=$src
if [[ ${1:-} == install ]]; then root=${2:?deployment directory}; fi
bin="$root/bin/qiuxs-gate"
export ENV_FILE="$root/.env"
pidfile="$root/run/server.pid"
marker="$root/run/drained-port"

fail() { echo "$*" >&2; exit 1; }

running() {
  [[ -s "$pidfile" ]] || return 1
  pid=$(<"$pidfile")
  [[ "$pid" =~ ^[1-9][0-9]*$ ]] || fail '无效 PID'
  kill -0 "$pid" 2>/dev/null || return 1
  [[ "$(<"/proc/$pid/stat")" != *") Z "* ]] || return 1
  [[ "/proc/$pid/exe" -ef "$bin" ]] || fail 'PID 与秋渡二进制不匹配，停止操作'
}

drain() {
  local port=$1
  if [[ -f "$marker" ]] && grep -Fxq "$port" "$marker"; then return; fi
  "$firewall" nat "$port" "$blackhole" "$blackhole_port"
  printf '%s\n' "$port" >> "$marker"
}

stop() {
  if running; then
    local port
    port=$("$bin" proxy-port)
    drain "$port"
    kill -TERM "$pid"
    for ((i=0;i<120;i++)); do
      if ! running; then rm -f "$pidfile"; return; fi
      sleep 1
    done
    fail '等待存量连接结束超时，保留摘流且不继续发布，请检查旧进程'
  fi
}

start() {
  local tag=$1 port
  [[ -x "$firewall" ]] || fail '防火墙脚本不可执行'
  port=$("$bin" proxy-port)
  if ! running; then
    mkdir -p "$root/logs" "$root/run"
    drain "$port"
    cd "$root"
    nohup "$bin" serve >>"$root/logs/server.log" 2>&1 </dev/null &
    echo "$!" > "$pidfile"
  fi
  for ((i=0;i<60;i++)); do
    sleep 1
    running || fail '启动失败，请检查 logs/server.log'
    if "$bin" probe "$tag" >/dev/null 2>&1; then
      if [[ -s "$marker" ]]; then
        while read -r old; do
          if [[ "$old" != "$port" ]]; then
            "$firewall" unat "$old" "$blackhole" "$blackhole_port"
          fi
        done < "$marker"
      fi
      "$firewall" unat "$port" "$blackhole" "$blackhole_port"
      rm -f "$marker"
      echo "秋渡 $tag 已就绪"
      return
    fi
  done
  fail '版本或健康检查未通过，停止滚动部署'
}

case ${1:-} in
  install)
    tag=${3:?release tag}
    [[ "$("$src/bin/qiuxs-gate" version)" == "$tag" ]] || fail '构建版本错误'
    [[ -x "$firewall" ]] || fail '防火墙脚本不可执行'
    ENV_FILE="$src/.env" "$src/bin/qiuxs-gate" proxy-port >/dev/null
    mkdir -p "$root"/{scripts,bin,run,logs}
    stop
    install -m 600 "$src/.env" "$root/.env"
    install -m 700 "$src/bin/qiuxs-gate" "$bin"
    install -m 700 "$src/scripts/server.sh" "$root/scripts/server.sh"
    start "$tag"
    ;;
  start) start "$("$bin" version)" ;;
  stop) stop ;;
  restart) stop; start "$("$bin" version)" ;;
  status) running && "$bin" probe "$("$bin" version)" || fail '秋渡未就绪' ;;
  *) fail '用法：server.sh start|stop|restart|status' ;;
esac
