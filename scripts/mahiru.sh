#!/usr/bin/env bash
# Mahiru 面板管理脚本：安装 / 更新 / 卸载 / 重置密码 / 状态 / 日志 …
#
# 一键安装（root；Debian / Ubuntu / RHEL 系 / Alpine，也可以在 LXC / OpenVZ 等容器里）：
#   curl -fsSL https://github.com/qixishunzi/Mahiru/releases/latest/download/mahiru.sh -o mahiru.sh && sh mahiru.sh
# 安装后输入 `mahiru` 打开菜单；也可直接带子命令运行（适合脚本 / 自动化）：
#   mahiru install [--mode selfsigned|proxy|http] [--port N] [--host IP或域名] [--url 公网地址] [--username NAME] [--force-config] [-y]
#   mahiru update [--version vX.Y.Z] [--force]      （Agent 程序一起更新到 Mahiru-Agent 的最新发布；面板里也可一键更新）
#   mahiru uninstall [--purge] [-y]
#   mahiru reset-password [--username NAME] [--reset-2fa]
#   mahiru status | info | start | stop | restart | log | backup | port N | url URL
# 环境变量：
#   MAHIRU_REPO           面板发布仓库（默认 qixishunzi/Mahiru）
#   MAHIRU_VERSION        面板版本（默认最新）
#   MAHIRU_AGENT_REPO     Agent 发布仓库（默认 qixishunzi/Mahiru-Agent，安装其最新发布）
#   MAHIRU_GH_PROXY       GitHub 下载加速前缀（可选，例如自建的反代地址，结尾带 /）
#   MAHIRU_FROM           从本地目录安装：mahiru-panel-linux-*、SHA256SUMS，
#                         Agent 放在子目录 agent/（mahiru-agent-linux-*、SHA256SUMS、VERSION）
# Run with sh (Alpine has no bash by default): install bash, then run again
# with it. This part must stay POSIX sh.
if [ -z "${BASH_VERSION:-}" ]; then
  if ! command -v bash >/dev/null 2>&1; then
    if command -v apk >/dev/null 2>&1; then apk add -q --no-cache bash >/dev/null || exit 1
    else echo "需要 bash" >&2; exit 1; fi
  fi
  exec bash "$0" "$@"
fi
set -euo pipefail

REPO="${MAHIRU_REPO:-qixishunzi/Mahiru}"
# the agent is released from its own repository; the panel hands out its
# latest release
AGENT_REPO="${MAHIRU_AGENT_REPO:-qixishunzi/Mahiru-Agent}"
VERSION="${MAHIRU_VERSION:-latest}"
GH_PROXY="${MAHIRU_GH_PROXY:-}"
FROM="${MAHIRU_FROM:-}"

BIN=/usr/local/bin/mahiru-panel
SELF=/usr/local/bin/mahiru
CONF_DIR=/etc/mahiru
CONF=$CONF_DIR/panel.yaml
DATA=/var/lib/mahiru
# UPSTATE: the root-owned state of the in-panel updater (status, log)
UPSTATE=/var/lib/mahiru-update
LOGDIR=/var/log/mahiru
AGENTS=/usr/share/mahiru/agent-binaries
UNIT=/etc/systemd/system/mahiru-panel.service
RCDIR=/etc/init.d # OpenRC services: mahiru-panel, mahiru-update
SVC=mahiru-panel

# ---------------------------------------------------------------- helpers
if [ -t 1 ]; then R=$'\e[31m' G=$'\e[32m' Y=$'\e[33m' B=$'\e[36m' D=$'\e[2m' N=$'\e[0m'; else R= G= Y= B= D= N=; fi
info() { echo "${B}==>${N} $*"; }
ok() { echo "${G}✓${N} $*"; }
warn() { echo "${Y}!${N} $*" >&2; }
die() { echo "${R}✗ $*${N}" >&2; exit 1; }
ASSUME_YES=0
interactive() { [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; }
# ask "问题" 默认值 → 回显答案
ask() {
  local q="$1" def="${2:-}" a
  if ! interactive; then echo "$def"; return; fi
  read -r -p "$q${def:+ [$def]}: " a </dev/tty || true
  echo "${a:-$def}"
}
# confirm "问题" [默认 n]：交互时询问；-y 时视为“是”；其它非交互情况取默认值
confirm() {
  local a
  [ "$ASSUME_YES" -eq 1 ] && return 0
  if ! interactive; then [ "${2:-n}" = y ]; return; fi
  read -r -p "$1 [$( [ "${2:-n}" = y ] && echo Y/n || echo y/N )]: " a </dev/tty || true
  a="${a:-${2:-n}}"
  [[ "$a" =~ ^[Yy] ]]
}
# optional "问题"：只在交互时询问，默认否（-y 也不会自动同意）
optional() {
  local a
  interactive || return 1
  read -r -p "$1 [y/N]: " a </dev/tty || true
  [[ "$a" =~ ^[Yy] ]]
}
# one work directory per run (in $WORK), removed on exit. Call it directly,
# not in $(…): a subshell would run the trap at once.
WORK=""
workdir() {
  [ -n "$WORK" ] || { WORK="$(mktemp -d)"; trap 'rm -rf "$WORK"' EXIT; }
}
need_root() { [ "$(id -u)" -eq 0 ] || die "请用 root 运行（sudo -i 后再执行）"; }
# the init system: systemd, or OpenRC (Alpine and other systemd-free systems)
init_system() {
  if [ -d /run/systemd/system ] && command -v systemctl >/dev/null; then echo systemd
  elif command -v openrc-run >/dev/null || [ -x /sbin/openrc-run ]; then echo openrc
  else echo none; fi
}
INIT="$(init_system)"
need_systemd() { [ "$INIT" != none ] || die "需要 systemd 或 OpenRC"; }
# the container kind (lxc, openvz, docker…), empty on a VM or bare metal
container() {
  local c=""
  if command -v systemd-detect-virt >/dev/null; then c="$(systemd-detect-virt -c 2>/dev/null || true)"; fi
  [ "$c" = none ] && c=""
  [ -n "$c" ] || c="$(tr '\0' '\n' </proc/1/environ 2>/dev/null | sed -n 's/^container=//p' | head -1)"
  [ -n "$c" ] || { [ -e /proc/vz ] && [ ! -e /proc/bc ] && c=openvz; }
  [ -n "$c" ] || { [ -e /.dockerenv ] && c=docker; }
  echo "$c"
}
# svc NAME start|stop|restart|enable|disable|state
svc() {
  local name="$1" op="$2"
  case "$INIT" in
    systemd)
      case "$op" in
        state) systemctl is-active "$name" 2>/dev/null || true ;;
        enable) systemctl enable --now "$name" ;;
        disable) systemctl disable --now "$name" ;;
        *) systemctl "$op" "$name" ;;
      esac ;;
    openrc)
      case "$op" in
        state) if rc-service "$name" status >/dev/null 2>&1; then echo active; else echo inactive; fi ;;
        enable) rc-update add "$name" default >/dev/null && rc-service "$name" start ;;
        disable) rc-service "$name" stop >/dev/null 2>&1; rc-update del "$name" default >/dev/null 2>&1 || true ;;
        *) rc-service "$name" "$op" ;;
      esac ;;
    *) die "需要 systemd 或 OpenRC" ;;
  esac
}
# Alpine: what the script and the panel use
alpine_deps() {
  command -v apk >/dev/null || return 0
  local want=()
  command -v curl >/dev/null || want+=(curl)
  [ -f /etc/ssl/certs/ca-certificates.crt ] || want+=(ca-certificates)
  command -v ss >/dev/null || want+=(iproute2)
  # GNU dd (iflag=nofollow) for the update requests
  dd --version >/dev/null 2>&1 || want+=(coreutils)
  command -v runuser >/dev/null || command -v su-exec >/dev/null || want+=(su-exec)
  [ ${#want[@]} -eq 0 ] || { info "安装依赖 ${want[*]}"; apk add -q --no-cache "${want[@]}" >/dev/null || die "安装依赖失败：${want[*]}"; }
}
arch() {
  case "$(uname -m)" in
    x86_64 | amd64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
    *) die "不支持的架构 $(uname -m)" ;;
  esac
}
installed() { [ -x "$BIN" ] && { [ -f "$UNIT" ] || [ -f "$RCDIR/$SVC" ]; }; }
as_panel() {
  if command -v runuser >/dev/null; then runuser -u mahiru -- "$BIN" "$@" --config "$CONF"
  else su-exec mahiru "$BIN" "$@" --config "$CONF"; fi
}
cur_version() { "$BIN" version 2>/dev/null | awk '{print $2}'; }
svc_state() { svc "$SVC" state; }
listen_raw() { sed -n 's/^listen:[[:space:]]*//p' "$CONF" 2>/dev/null | head -1 | sed -E 's/[[:space:]]*(#.*)?$//; s/^"(.*)"$/\1/; s/^'\''(.*)'\''$/\1/'; }
listen_port() {
  local raw; raw="$(listen_raw)"
  [[ "$raw" == *:* ]] || return 0
  echo "${raw##*:}"
}
listen_host() {
  local raw; raw="$(listen_raw)"
  [[ "$raw" == *:* ]] || return 0
  echo "${raw%:*}"
}
tls_on() { grep -qE '^\s*cert_file: *"?[^" #]+' "$CONF" 2>/dev/null; }
site_value() { as_panel site 2>/dev/null | sed -n "s/^$1=//p"; }
sqlite_db_path() {
  local drv="" dsn=""
  if [ -f "$DATA/database.json" ]; then
    drv="$(sed -n 's/.*"driver"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$DATA/database.json" | head -1)"
    dsn="$(sed -n 's/.*"dsn"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$DATA/database.json" | head -1)"
  fi
  [ -n "$drv" ] || drv="$(sed -n 's/^[[:space:]]*driver:[[:space:]]*"\{0,1\}\([^"#[:space:]]*\).*/\1/p' "$CONF" 2>/dev/null | head -1)"
  [ "${drv:-sqlite}" = sqlite ] || return 1
  [ -n "$dsn" ] || dsn="$(sed -n 's/^[[:space:]]*dsn:[[:space:]]*"\{0,1\}\([^"#]*\)"\{0,1\}.*/\1/p' "$CONF" 2>/dev/null | head -1 | sed 's/[[:space:]]*$//')"
  dsn="${dsn%%[?]*}"
  echo "${dsn:-$DATA/mahiru.db}"
}

port_free() { ! ss -lntuH 2>/dev/null | awk '{print $5}' | grep -qE "[:.]$1\$"; }
# DEFAULT_PORT is the panel port the installer suggests (a random free one
# when it is taken).
DEFAULT_PORT=1206
default_port() {
  if port_free "$DEFAULT_PORT"; then echo "$DEFAULT_PORT"; else random_port; fi
}
random_port() {
  local p i
  for i in $(seq 1 50); do
    p=$((RANDOM % 40000 + 20000))
    port_free "$p" && { echo "$p"; return; }
  done
  die "找不到空闲端口"
}
public_ip() {
  local ip u
  for u in https://api.ipify.org https://ipv4.icanhazip.com https://ifconfig.me/ip; do
    ip="$(curl -4 -fsS --max-time 4 "$u" 2>/dev/null | tr -d '[:space:]')" || true
    [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] && { echo "$ip"; return; }
  done
  ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="src") {print $(i+1); exit}}'
}

# ---------------------------------------------------------------- downloads
gh() { echo "${GH_PROXY}$1"; }
# latest_version [REPO]: tag of the latest release
# (the API directly first: it is usually reachable where downloads are slow,
# and many download mirrors do not pass API requests)
latest_version() {
  local u="https://api.github.com/repos/${1:-$REPO}/releases/latest" v
  v="$(curl -fsSL --max-time 15 "$u" 2>/dev/null | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)"
  if [ -z "$v" ] && [ -n "$GH_PROXY" ]; then
    v="$(curl -fsSL --max-time 15 "$(gh "$u")" 2>/dev/null | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)"
  fi
  echo "$v"
}
release_base() {
  if [ "$2" = latest ]; then echo "https://github.com/$1/releases/latest/download"; else echo "https://github.com/$1/releases/download/$2"; fi
}
# dl_sums BASE DIR: SHA256SUMS straight from GitHub (a download mirror must
# not vouch for the files it serves); the mirror only when GitHub cannot be
# reached
dl_sums() {
  info "下载 SHA256SUMS"
  curl -fsSL --retry 2 --connect-timeout 10 --max-time 60 "$1/SHA256SUMS" -o "$2/SHA256SUMS" 2>/dev/null && return 0
  rm -f "$2/SHA256SUMS"
  [ -n "$GH_PROXY" ] || return 1
  warn "无法直连 GitHub，校验文件改经下载加速前缀获取"
  curl -fsSL --retry 2 --connect-timeout 15 "$(gh "$1/SHA256SUMS")" -o "$2/SHA256SUMS" 2>/dev/null && return 0
  rm -f "$2/SHA256SUMS"
  return 1
}
# dl BASE FILE DIR
dl() {
  info "下载 $2"
  # a progress bar only on a terminal: the online update writes this to a log
  local bar=(-sS)
  [ -t 2 ] && bar=(--progress-bar)
  curl -fL --retry 3 --connect-timeout 15 "${bar[@]}" "$(gh "$1/$2")" -o "$3/$2" && return 0
  rm -f "$3/$2"
  return 1
}
# verify_file DIR FILENAME: verify FILENAME against DIR/SHA256SUMS on both GNU coreutils and BusyBox
verify_file() {
  local dir="$1" filename="$2"
  if [ -f "$dir/SHA256SUMS" ]; then
    grep -Eq "[[:space:]]\*?(\./)?${filename}\$" "$dir/SHA256SUMS" || die "校验失败：SHA256SUMS 中缺少 $filename"
    (cd "$dir" && grep -E "[[:space:]]\*?(\./)?${filename}\$" SHA256SUMS | sha256sum -c - >/dev/null) || die "校验失败：$filename 不完整或被篡改"
  else
    [ -n "$FROM" ] || die "缺少 SHA256SUMS，无法校验 $filename"
    warn "本地目录没有 SHA256SUMS，跳过校验 $filename"
  fi
}
# fetch_panel DIR VERSION: the panel binary for this machine, checksum verified
fetch_panel() {
  local dir="$1" ver="$2" a f filename
  a="$(arch)"
  filename="mahiru-panel-linux-$a"
  if [ -n "$FROM" ]; then
    info "从本地目录 $FROM 安装"
    for f in "$filename" SHA256SUMS; do [ -f "$FROM/$f" ] && cp "$FROM/$f" "$dir/"; done
  else
    local base; base="$(release_base "$REPO" "$ver")"
    dl_sums "$base" "$dir" || die "下载失败：SHA256SUMS（网络不通时可设置 MAHIRU_GH_PROXY 或用 MAHIRU_FROM 从本地安装）"
    dl "$base" "$filename" "$dir" || die "下载失败：$filename（网络不通时可设置 MAHIRU_GH_PROXY 或用 MAHIRU_FROM 从本地安装）"
  fi
  [ -f "$dir/$filename" ] || die "缺少 $filename"
  verify_file "$dir" "$filename"
  ok "面板程序校验通过"
  chmod 0755 "$dir/$filename"
}
# agent_target: the agent to install, the latest release of $AGENT_REPO
agent_target() { latest_version "$AGENT_REPO"; }
# fetch_agent DIR: the agent binaries the panel hands to servers (both
# architectures) and their VERSION, from the latest Mahiru-Agent release
fetch_agent() {
  local dir="$1" filename target verified=0
  mkdir -p "$dir"
  if [ -n "$FROM" ]; then
    [ -d "$FROM/agent" ] || { warn "本地目录没有 agent/ 子目录"; return 1; }
    for filename in mahiru-agent-linux-amd64 mahiru-agent-linux-arm64 SHA256SUMS VERSION; do
      if [ -f "$FROM/agent/$filename" ]; then cp "$FROM/agent/$filename" "$dir/"; fi
    done
  else
    target="$(agent_target)"
    [ -n "$target" ] || { warn "获取 Agent 最新版本失败（$AGENT_REPO）"; return 1; }
    local base; base="$(release_base "$AGENT_REPO" "$target")"
    dl_sums "$base" "$dir" || { warn "下载 Agent 失败（$AGENT_REPO $target）"; return 1; }
    for filename in mahiru-agent-linux-amd64 mahiru-agent-linux-arm64; do
      dl "$base" "$filename" "$dir" || warn "跳过 $filename"
    done
    echo "$target" >"$dir/VERSION"
  fi
  for filename in mahiru-agent-linux-amd64 mahiru-agent-linux-arm64; do
    [ -f "$dir/$filename" ] || continue
    if [ -f "$dir/SHA256SUMS" ]; then
      if ! grep -Eq "[[:space:]]\*?(\./)?${filename}\$" "$dir/SHA256SUMS" || ! (cd "$dir" && grep -E "[[:space:]]\*?(\./)?${filename}\$" SHA256SUMS | sha256sum -c - >/dev/null); then
        warn "Agent 程序校验失败：$filename"
        rm -f "$dir/$filename"
        return 1
      fi
    elif [ -z "$FROM" ]; then
      warn "缺少 SHA256SUMS，无法校验 $filename"
      return 1
    fi
    chmod 0755 "$dir/$filename"
    verified=1
  done
  [ "$verified" -eq 1 ] || { warn "没有可用的 Agent 程序"; return 1; }
  ok "Agent 程序校验通过（版本 $(cat "$dir/VERSION" 2>/dev/null || echo 未知)）"
}
install_agents() {
  local a
  install -d -m 0755 "$AGENTS"
  for a in amd64 arm64; do
    if [ -f "$1/mahiru-agent-linux-$a" ]; then install -m 0755 "$1/mahiru-agent-linux-$a" "$AGENTS/"; fi
  done
  if [ -f "$1/VERSION" ]; then install -m 0644 "$1/VERSION" "$AGENTS/VERSION"; else rm -f "$AGENTS/VERSION"; fi
}
agent_version() { cat "$AGENTS/VERSION" 2>/dev/null || true; }
# update_agents WORKDIR FORCE: refresh the agent binaries the panel hands
# out to the latest agent release (FORCE=1 reinstalls it when current)
update_agents() {
  local tmp="$1" force="$2" cur target=""
  cur="$(agent_version)"
  if [ -z "$FROM" ]; then
    target="$(agent_target)"
    [ -n "$target" ] || { warn "获取 Agent 版本失败，Agent 程序未更新"; return 0; }
    info "Agent：当前版本 ${cur:-未知}，目标版本 $target"
    if [ "$force" -eq 0 ] && [ "$cur" = "$target" ]; then ok "Agent 程序已经是最新版本"; return 0; fi
  elif [ "$force" -eq 0 ] && [ -n "$cur" ] && [ "$cur" = "$(cat "$FROM/agent/VERSION" 2>/dev/null)" ]; then
    ok "Agent 程序已经是最新版本（$cur）"
    return 0
  fi
  fetch_agent "$tmp/agent" || { warn "Agent 程序未更新"; return 0; }
  install_agents "$tmp/agent"
  ok "Agent 程序已更新到 $(agent_version)（在服务器页一键升级各服务器）"
}
# firewall_hint PORT: a host firewall that is on (firewalld on Rocky / Alma /
# CentOS / Fedora, ufw on Ubuntu) blocks the panel until its port is opened.
# The script does not change firewall rules itself; it says what to run.
firewall_hint() {
  if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
    echo "  ${Y}检测到 firewalld 已开启，请放行端口：firewall-cmd --permanent --add-port=$1/tcp && firewall-cmd --reload${N}"
  elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "^Status: active"; then
    echo "  ${Y}检测到 ufw 已开启，请放行端口：ufw allow $1/tcp${N}"
  fi
}
# fetch_self DIR VERSION: prints the path of the management script of a
# release, checked against that release's SHA256SUMS (which must list it)
fetch_self() {
  local dir="$1/self" base filename="mahiru.sh"
  mkdir -p "$dir"
  base="$(release_base "$REPO" "$2")"
  { dl_sums "$base" "$dir" && dl "$base" "$filename" "$dir"; } >&2 || return 1
  grep -Eq "[[:space:]]\*?(\./)?${filename}\$" "$dir/SHA256SUMS" || { warn "该版本的 SHA256SUMS 不含 mahiru.sh"; return 1; }
  (cd "$dir" && grep -E "[[:space:]]\*?(\./)?${filename}\$" SHA256SUMS | sha256sum -c - >/dev/null) >&2 || { warn "mahiru.sh 校验失败"; return 1; }
  echo "$dir/mahiru.sh"
}
# install_self [FILE]: install the management command: a verified release
# copy, MAHIRU_FROM, or the script that is running
install_self() {
  local src="${1:-}"
  if [ -z "$src" ]; then
    if [ -n "$FROM" ] && [ -f "$FROM/mahiru.sh" ]; then src="$FROM/mahiru.sh"
    elif [ -f "${BASH_SOURCE[0]:-}" ] && [ "${BASH_SOURCE[0]}" != "$SELF" ] && [ "${BASH_SOURCE[0]#/dev/fd}" = "${BASH_SOURCE[0]}" ] && [ "${BASH_SOURCE[0]#/proc/}" = "${BASH_SOURCE[0]}" ]; then src="${BASH_SOURCE[0]}"
    fi
  fi
  if [ -z "$src" ]; then
    warn "管理命令 mahiru 未更新（不影响面板）"
    return
  fi
  install -m 0755 "$src" "$SELF.new" && mv -f "$SELF.new" "$SELF"
}

write_config() { # write_config LISTEN CERT KEY PROXIES
  cat >"$CONF" <<EOF
# Mahiru 面板配置（由 mahiru 管理脚本生成；可用 MAHIRU_* 环境变量覆盖）
listen: "$1"
data_dir: $DATA
public_url: ""
secret_key: ""
trusted_proxies: [$4]
database:
  driver: sqlite
  dsn: ""
tls:
  cert_file: "$2"
  key_file: "$3"
log:
  level: info
  file: $LOGDIR/panel.log
  json: false
session:
  admin_ttl: 12h
  user_ttl: 720h
agent:
  registration_ttl: 30m
  offline_after: 45s
  binary_dir: $AGENTS
subscription:
  path_prefix: /sub
  rate_per_min: 30
  cache_ttl: 5m
shutdown_grace: 15s
EOF
  chmod 0640 "$CONF"
  chgrp mahiru "$CONF"
}

write_unit() {
  if [ "$INIT" = openrc ]; then write_openrc; return; fi
  cat >"$UNIT" <<'EOF'
[Unit]
Description=Mahiru Panel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=mahiru
Group=mahiru
ExecStart=/usr/local/bin/mahiru-panel serve --config /etc/mahiru/panel.yaml
Restart=always
RestartSec=3
LimitNOFILE=65536
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
StateDirectory=mahiru
StateDirectoryMode=0700
LogsDirectory=mahiru
LogsDirectoryMode=0750
ReadWritePaths=/var/lib/mahiru -/var/log/mahiru
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
EOF
  # in a container (LXC, OpenVZ…) the sandboxing needs namespaces the
  # container may not allow: the service would not start
  if [ -n "$(container)" ]; then
    sed -i -E '/^(ProtectSystem|ProtectHome|PrivateTmp|PrivateDevices|ProtectKernelTunables|ProtectKernelModules|ProtectControlGroups|ReadWritePaths)=/d' "$UNIT"
  fi
  systemctl daemon-reload
}

# OpenRC (Alpine): the panel as user mahiru with the right to bind ports
# below 1024; supervise-daemon restarts it like systemd does (the setup
# wizard and restores exit and expect to be started again)
write_openrc() {
  cat >"$RCDIR/$SVC" <<'EOF'
#!/sbin/openrc-run
name="Mahiru Panel"
description="Mahiru Panel"
supervisor=supervise-daemon
command=/usr/local/bin/mahiru-panel
command_args="serve --config /etc/mahiru/panel.yaml"
command_user="mahiru:mahiru"
capabilities="^cap_net_bind_service"
respawn_delay=3
respawn_max=0
output_log=/var/log/mahiru/stdout.log
error_log=/var/log/mahiru/stdout.log
rc_ulimit="-n 65536"

depend() {
  need net
  after firewall
}
EOF
  chmod 0755 "$RCDIR/$SVC"
}

# write_update_units: the panel asks for an update by writing
# $DATA/update/request (a version, "latest", "reinstall" or "agent");
# mahiru-update.path starts mahiru-update.service, which runs `mahiru
# panel-update` as root: the usual backup / download / verify / restart /
# rollback, with its output in $UPSTATE/log and the result in
# $UPSTATE/status. $UPSTATE belongs to root (the panel only reads it), so
# nothing the panel user controls is ever written or chowned by root.
write_update_units() {
  install -d -o mahiru -g mahiru -m 0750 "$DATA/update"
  install -d -o root -g root -m 0755 "$UPSTATE"
  # files an older updater left in the panel's directory
  rm -f "$DATA/update/log" "$DATA/update/status" "$DATA/update/.enabled"
  if [ "$INIT" = openrc ]; then
    cat >"$RCDIR/mahiru-update" <<'EOF'
#!/sbin/openrc-run
name="Mahiru panel updates"
description="Runs the updates requested from the panel"
supervisor=supervise-daemon
command=/usr/local/bin/mahiru
command_args="update-watch"
respawn_delay=5
respawn_max=0

depend() {
  need net
}
EOF
    chmod 0755 "$RCDIR/mahiru-update"
    rc-update add mahiru-update default >/dev/null 2>&1 || true
    # it runs this script: started once the script is in place (install
    # starts it after install_self)
    [ ! -x "$SELF" ] || rc-service mahiru-update restart >/dev/null 2>&1 || true
    : >"$UPSTATE/.enabled"
    return
  fi
  cat >/etc/systemd/system/mahiru-update.path <<'EOF'
[Unit]
Description=Mahiru panel update requests

[Path]
PathExists=/var/lib/mahiru/update/request

[Install]
WantedBy=multi-user.target
EOF
  cat >/etc/systemd/system/mahiru-update.service <<'EOF'
[Unit]
Description=Mahiru panel update (requested from the panel)

[Service]
Type=oneshot
# optional: MAHIRU_GH_PROXY=https://mirror.example/ for networks that cannot reach GitHub
EnvironmentFile=-/etc/mahiru/update.env
ExecStart=/usr/local/bin/mahiru panel-update
EOF
  systemctl daemon-reload
  systemctl enable --now mahiru-update.path >/dev/null 2>&1 || true
  : >"$UPSTATE/.enabled"
}

# cmd_update_watch (OpenRC): what mahiru-update.path does on systemd
cmd_update_watch() {
  need_root
  while true; do
    if [ -e "$DATA/update/request" ] || [ -L "$DATA/update/request" ]; then
      # optional: MAHIRU_GH_PROXY=https://mirror.example/ (like the systemd service)
      ( [ -f /etc/mahiru/update.env ] && set -a && . /etc/mahiru/update.env; "$SELF" panel-update ) || true
    fi
    sleep 2
  done
}

# cmd_panel_update: one update requested from the panel
cmd_panel_update() {
  need_root
  local req="$DATA/update/request" st="$UPSTATE" v
  install -d -o root -g root -m 0755 "$st"
  [ -e "$req" ] || [ -L "$req" ] || return 0
  # the request belongs to the panel user: never follow a link, read 64 bytes
  if [ -L "$req" ] || [ ! -f "$req" ]; then
    rm -f "$req"
    echo "无效的更新请求" >"$st/log"
    echo failed >"$st/status"
    return 0
  fi
  v="$(dd if="$req" iflag=nofollow bs=64 count=1 2>/dev/null | tr -cd 'A-Za-z0-9.+-')"
  # status first, then the request goes: the panel never sees an old result
  # for a new request
  echo running >"$st/status"
  rm -f "$req"
  if ! [[ "$v" =~ ^(latest|agent|reinstall|v[0-9][0-9A-Za-z.+-]*)$ ]]; then
    echo "无效的版本：$v" >"$st/log"
    echo failed >"$st/status"
  else
    local rc=0
    # "agent": install the latest agent program (again, when current);
    # "reinstall": install the latest panel release again, agent included
    if [ "$v" = agent ]; then
      (ASSUME_YES=1 cmd_agents --force) >"$st/log" 2>&1 || rc=$?
    elif [ "$v" = reinstall ]; then
      (ASSUME_YES=1 cmd_update --force) >"$st/log" 2>&1 || rc=$?
    else
      (ASSUME_YES=1 cmd_update --version "$v") >"$st/log" 2>&1 || rc=$?
    fi
    if [ "$rc" -eq 0 ]; then echo ok >"$st/status"; else echo failed >"$st/status"; fi
  fi
  chmod 0644 "$st/log" "$st/status" 2>/dev/null || true
}

wait_ready() {
  local port bhost probe scheme i
  port="$(listen_port)"
  bhost="$(listen_host)"
  case "$bhost" in
    "" | "0.0.0.0" | "[::]" | "::" | "*") probe="127.0.0.1" ;;
    "[::1]" | "::1") probe="[::1]" ;;
    "["*"]") probe="$bhost" ;;
    *:*) probe="[$bhost]" ;;
    *) probe="$bhost" ;;
  esac
  scheme=http; tls_on && scheme=https
  for i in $(seq 1 30); do
    curl -fsSk --max-time 2 "$scheme://$probe:${port:-1206}/readyz" >/dev/null 2>&1 && return 0
    if [ "$bhost" = "[::]" ] || [ "$bhost" = "::" ]; then
      curl -fsSk --max-time 2 "$scheme://[::1]:${port:-1206}/readyz" >/dev/null 2>&1 && return 0
    fi
    sleep 1
  done
  return 1
}

# ---------------------------------------------------------------- install
cmd_install() {
  local mode="" port="" host="" url="" user="" force_config=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --mode) mode="$2"; shift 2 ;;
      --port) port="$2"; shift 2 ;;
      --host) host="$2"; shift 2 ;;
      --url) url="$2"; shift 2 ;;
      --username) user="$2"; shift 2 ;;
      --force-config) force_config=1; shift ;;
      -y | --yes) ASSUME_YES=1; shift ;;
      *) die "未知参数 $1" ;;
    esac
  done
  need_root; need_systemd
  installed && die "面板已经安装（版本 $(cur_version)）。更新请运行：mahiru update"
  alpine_deps
  command -v runuser >/dev/null || command -v su-exec >/dev/null || die "缺少命令 runuser"
  for c in curl sha256sum ss; do command -v "$c" >/dev/null || die "缺少命令 $c，请先安装（Debian/Ubuntu: apt install -y curl iproute2 coreutils util-linux；Rocky/Alma/CentOS/Fedora: dnf install -y curl iproute coreutils util-linux）"; done

  echo
  echo "${B}安装 Mahiru 面板${N}"
  # data or config kept by an earlier `mahiru uninstall`: reuse it (admins,
  # nodes, users, the secret key, panel.yaml) so installed agents keep working
  local reuse=0 keep_conf=0
  if [ -f "$DATA/mahiru.db" ] || [ -f "$DATA/database.json" ]; then
    reuse=1
    warn "检测到上次卸载时保留的数据（$DATA），将沿用：管理员、节点、用户都不变"
  fi
  if [ -f "$CONF" ] && [ "$force_config" -eq 0 ]; then
    keep_conf=1
    reuse=1
    [ -n "$port" ] || port="$(listen_port)"
    if [ -z "$mode" ]; then
      if tls_on; then mode=selfsigned
      elif [ "$(listen_host)" = "127.0.0.1" ] || [ "$(listen_host)" = "[::1]" ]; then mode=proxy
      else mode=http; fi
    fi
  fi
  if [ -z "$mode" ]; then
    if interactive; then
      echo "  1) 没有域名：面板用自签名 HTTPS，Agent 按证书指纹校验（推荐，浏览器首次访问会提示证书不受信任）"
      echo "  2) 有域名：已用 Nginx / Caddy / 宝塔 等反向代理提供 HTTPS，面板只监听本机"
      echo "  3) HTTP：不加密，仅用于测试"
      case "$(ask "选择" 1)" in 2) mode=proxy ;; 3) mode=http ;; *) mode=selfsigned ;; esac
    else
      mode=selfsigned
    fi
  fi
  case "$mode" in selfsigned | proxy | http) ;; *) die "--mode 只能是 selfsigned、proxy 或 http" ;; esac

  local listen cert="" key="" proxies=""
  if [ "$mode" = proxy ]; then
    port="${port:-$(ask "面板本机端口（反向代理转发到 127.0.0.1:端口）" "$(default_port)")}"
    url="${url:-$(ask "面板公网地址（例如 https://panel.example.com）" "")}"
    [[ "$url" =~ ^https?:// ]] || die "请填写面板的公网地址，例如 https://panel.example.com"
    listen="127.0.0.1:$port"
    proxies='"127.0.0.1", "::1"'
  else
    port="${port:-$(ask "面板端口" "$(default_port)")}"
    if [ -z "$host" ]; then
      info "检测公网 IP …"
      host="$(ask "面板地址（IP 或已解析的域名）" "$(public_ip)")"
    fi
    [ -n "$host" ] || die "无法确定面板地址，请用 --host 指定"
    listen=":$port"
    local scheme=https; [ "$mode" = http ] && scheme=http
    local h="$host"; [[ "$host" == *:* ]] && h="[$host]"
    if [ -n "$url" ]; then
      [[ "$url" =~ ^https?:// ]] || die "--url 需要完整地址，例如 https://panel.example.com"
    elif { [ "$scheme" = https ] && [ "$port" = 443 ]; } || { [ "$scheme" = http ] && [ "$port" = 80 ]; }; then
      url="$scheme://$h"
    else
      url="$scheme://$h:$port"
    fi
  fi
  [[ "$port" =~ ^[0-9]+$ ]] && [ "$port" -ge 1 ] && [ "$port" -le 65535 ] || die "端口无效：$port"
  port_free "$port" || die "端口 $port 已被占用"

  workdir; local tmp="$WORK"
  fetch_panel "$tmp" "$VERSION"
  local have_agent=1
  fetch_agent "$tmp/agent" || have_agent=0

  info "安装文件"
  if ! id mahiru >/dev/null 2>&1; then
    if command -v useradd >/dev/null; then useradd --system --home "$DATA" --shell /usr/sbin/nologin mahiru
    else addgroup -S mahiru 2>/dev/null || true; adduser -S -D -H -h "$DATA" -s /sbin/nologin -G mahiru mahiru; fi
  fi
  install -d -o mahiru -g mahiru -m 0700 "$DATA"
  install -d -o mahiru -g mahiru -m 0750 "$LOGDIR"
  # shared with an agent on the same host: the panel user must be able to
  # enter it (an older agent installer made it 0700); agent.json stays 0600
  install -d -m 0755 "$CONF_DIR"
  chmod 0755 "$CONF_DIR"
  install -m 0755 "$tmp/mahiru-panel-linux-$(arch)" "$BIN"
  install -d -m 0755 "$AGENTS"
  [ "$have_agent" -eq 0 ] || install_agents "$tmp/agent"
  if [ "$mode" != proxy ] && [ "$mode" != http ]; then
    cert="$DATA/tls/cert.pem"; key="$DATA/tls/key.pem"
  fi
  if [ "$keep_conf" -eq 1 ]; then
    info "保留已有配置文件 $CONF（如需重写默认配置请加 --force-config）"
    chmod 0640 "$CONF"
    chgrp mahiru "$CONF" 2>/dev/null || true
    if [ -n "$cert" ]; then
      local c_existing k_existing
      c_existing="$(sed -n 's/^[[:space:]]*cert_file:[[:space:]]*"\{0,1\}\([^"#]*\)"\{0,1\}.*/\1/p' "$CONF" | head -1 | sed 's/[[:space:]]*$//')"
      k_existing="$(sed -n 's/^[[:space:]]*key_file:[[:space:]]*"\{0,1\}\([^"#]*\)"\{0,1\}.*/\1/p' "$CONF" | head -1 | sed 's/[[:space:]]*$//')"
      [ -z "$c_existing" ] || cert="$c_existing"
      [ -z "$k_existing" ] || key="$k_existing"
    fi
  else
    write_config "$listen" "$cert" "$key" "$proxies"
  fi
  local pin=""
  if [ -n "$cert" ]; then
    # keep the existing certificate: agents trust exactly its pin
    if [ "$reuse" -eq 1 ] && [ -f "$cert" ] && [ -f "$key" ]; then
      pin="$(as_panel tls pin 2>>"$tmp/init.log" || true)"
    fi
    [ -n "$pin" ] || pin="$(as_panel tls self-signed --host "$host" 2>>"$tmp/init.log" | sed -n 's/^pin=//p')"
    [ -n "$pin" ] || { cat "$tmp/init.log" >&2; die "生成证书失败"; }
  fi

  local out pw=""
  if [ "$reuse" -eq 1 ] && as_panel site 2>/dev/null | grep -q '^initialized=true'; then
    info "沿用原有管理员"
    as_panel site --public-url "$url" >/dev/null || die "更新面板地址失败"
  elif [ -n "$user" ]; then
    # --username: create the administrator here instead of in the browser
    info "初始化管理员"
    out="$(as_panel init --username "$user" --random --public-url "$url" 2>"$tmp/init.log")" || { cat "$tmp/init.log" >&2; die "初始化失败"; }
    pw="$(echo "$out" | sed -n 's/^password: //p')"
  else
    as_panel site --public-url "$url" >/dev/null || die "设置面板地址失败"
  fi
  [ "$mode" = http ] && as_panel site --insecure-agents on >/dev/null

  write_unit
  write_update_units
  svc "$SVC" enable >/dev/null 2>&1 || true
  wait_ready || { panel_log 30 >&2 || true; die "面板没有启动，日志见上方"; }
  local self=""
  [ -n "$FROM" ] || self="$(fetch_self "$tmp" "$VERSION")" || self=""
  install_self "$self"
  [ "$INIT" != openrc ] || rc-service mahiru-update restart >/dev/null 2>&1 || true

  echo
  ok "${G}Mahiru 面板安装完成${N}（版本 $(cur_version)）"
  local link=""
  [ -n "$pw" ] || link="$(as_panel setup-token 2>/dev/null || true)"
  echo "  地址      $url"
  if [ -n "$pw" ]; then
    echo "  用户名    $user"
    echo "  密码      $pw"
    echo "  ${D}密码只显示这一次；忘记时运行 mahiru 选择“重置管理员密码”。${N}"
  elif [ -n "$link" ]; then
    echo "  ${G}打开设置链接完成初始化（数据库、管理员、面板名称和图标）：${N}"
    echo "  $link"
    echo "  ${D}链接只能用一次；再次查看运行 mahiru info。${N}"
  else
    echo "  管理员    沿用原有账号和密码${D}（忘记时运行 mahiru 选择“重置管理员密码”）${N}"
  fi
  case "$mode" in
    selfsigned)
      echo "  ${Y}浏览器会提示“连接不是私密连接”：这是自签名证书，点“高级 → 继续访问”即可。${N}"
      echo "  ${D}Agent 安装命令里带有证书指纹 ${pin}，只信任这张证书。${N}" ;;
    proxy) echo "  ${D}请让反向代理把 $url 转发到 http://127.0.0.1:$port（WebSocket 需要透传）。${N}" ;;
    http) echo "  ${R}HTTP 模式不加密，账号密码和节点配置都以明文传输，只用于测试。${N}" ;;
  esac
  [ "$have_agent" -eq 1 ] || echo "  ${Y}没有下载到 Agent 程序，暂时无法添加服务器；网络恢复后运行 mahiru update 补上。${N}"
  firewall_hint "$port"
  echo "  ${D}云服务器请在安全组放行 TCP $port。之后输入 mahiru 打开管理菜单。${N}"
}

# ---------------------------------------------------------------- update
cmd_update() {
  local force=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --version) VERSION="$2"; shift 2 ;;
      --force) force=1; shift ;;
      -y | --yes) ASSUME_YES=1; shift ;;
      *) die "未知参数 $1" ;;
    esac
  done
  need_root
  installed || die "面板未安装"
  alpine_deps
  local cur target="" panel=1
  cur="$(cur_version)"
  if [ -z "$FROM" ]; then
    target="$VERSION"
    [ "$target" = latest ] && target="$(latest_version)"
    [ -n "$target" ] || die "获取最新版本失败（网络不通时可设置 MAHIRU_GH_PROXY 或用 MAHIRU_FROM）"
    info "面板：当前版本 $cur，目标版本 $target"
    if [ "$force" -eq 0 ] && [ "v${cur#v}" = "v${target#v}" ]; then ok "面板已经是最新版本"; panel=0; fi
  fi
  workdir; local tmp="$WORK"
  if [ "$panel" -eq 1 ]; then
    fetch_panel "$tmp" "${target:-latest}"
    local new="$tmp/mahiru-panel-linux-$(arch)"
    "$new" version >/dev/null || die "新版本无法运行"
    info "备份数据库"
    local db_path="" db_bak="" bak_out=""
    if db_path="$(sqlite_db_path)"; then
      bak_out="$(as_panel backup create)" || die "备份失败，已取消更新"
      echo "$bak_out"
      db_bak="$(echo "$bak_out" | sed -n 's/^backup written to //p' | tail -1)"
    else
      warn "当前使用外部数据库（PostgreSQL），跳过本地 SQLite 文件备份"
    fi
    cp -f "$BIN" "$BIN.previous"
    install -m 0755 "$new" "$BIN"
    svc "$SVC" restart
    if ! wait_ready; then
      warn "新版本没有启动，回滚到 $cur"
      svc "$SVC" stop >/dev/null 2>&1 || true
      install -m 0755 "$BIN.previous" "$BIN"
      if [ -n "$db_bak" ] && [ -f "$db_bak" ] && [ -n "$db_path" ]; then
        info "恢复更新前的 SQLite 数据库备份（$db_bak）"
        rm -f "${db_path}-wal" "${db_path}-shm"
        install -o mahiru -g mahiru -m 0600 "$db_bak" "$db_path"
      fi
      svc "$SVC" start
      if wait_ready; then
        die "更新失败，已回滚到 $cur（程序与数据库均已恢复）"
      else
        panel_log 30 >&2 || true
        die "更新失败，已回滚程序与数据库，但服务仍未就绪，请检查上方日志"
      fi
    fi
    ok "面板已更新到 $(cur_version)"
  fi
  # the freshly installed script does the rest: the agent step and the
  # in-panel updater then follow the new release's rules, not this script's
  local self=""
  [ -n "$FROM" ] || self="$(fetch_self "$tmp" "${target:-latest}")" || self=""
  install_self "$self"
  local fa=""
  [ "$force" -eq 1 ] && fa="--force"
  # (MAHIRU_FROM / MAHIRU_GH_PROXY reach it through the environment; a script
  # without the agents command falls back to this one). Quietly: the update
  # log is the panel's; servers are upgraded from the 服务器 page.
  "$SELF" agents $fa >/dev/null 2>&1 || update_agents "$tmp" "$force" >/dev/null 2>&1 || true
  "$SELF" units >/dev/null 2>&1 || true
}

# cmd_agents [--force]: refresh the agent binaries the panel hands out to the
# latest agent release; --force reinstalls it when already current (called by
# `mahiru update` after it installed itself, and by the panel's online update)
cmd_agents() {
  local force=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --panel-version) shift 2 ;; # passed by older scripts, not used
      --force) force=1; shift ;;
      *) die "未知参数 $1" ;;
    esac
  done
  need_root
  installed || die "面板未安装"
  alpine_deps
  workdir
  update_agents "$WORK" "$force"
}

# ---------------------------------------------------------------- uninstall
cmd_uninstall() {
  local purge=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --purge) purge=1; shift ;;
      -y | --yes) ASSUME_YES=1; shift ;;
      *) die "未知参数 $1" ;;
    esac
  done
  need_root
  installed || [ -f "$BIN" ] || die "面板未安装"
  confirm "确定卸载 Mahiru 面板吗？" n || { echo "已取消"; return; }
  if [ "$purge" -eq 0 ]; then
    optional "同时删除全部数据（数据库、密钥、备份、证书）吗？删除后无法恢复" && purge=1
  fi
  if [ "$purge" -eq 1 ] && interactive; then
    local a; read -r -p "输入 DELETE 确认删除全部数据: " a </dev/tty || true
    [ "$a" = DELETE ] || { purge=0; warn "未确认，数据将保留"; }
  fi
  if [ "$INIT" = openrc ]; then
    svc "$SVC" disable >/dev/null 2>&1 || true
    svc mahiru-update disable >/dev/null 2>&1 || true
  else
    systemctl disable --now "$SVC" mahiru-update.path mahiru-update.service >/dev/null 2>&1 || true
  fi
  rm -f "$UNIT" "$BIN" "$BIN.previous" /etc/systemd/system/mahiru-update.path /etc/systemd/system/mahiru-update.service \
    "$RCDIR/$SVC" "$RCDIR/mahiru-update"
  [ "$INIT" != systemd ] || systemctl daemon-reload || true
  if [ "$purge" -eq 1 ]; then
    rm -rf "$DATA" "$LOGDIR" /usr/share/mahiru "$CONF" "$UPSTATE"
    rmdir "$CONF_DIR" 2>/dev/null || true
    if id mahiru >/dev/null 2>&1; then userdel mahiru 2>/dev/null || deluser mahiru 2>/dev/null || true; fi
    ok "面板和全部数据已删除"
  else
    ok "面板已卸载，数据保留在 $DATA 与 $CONF（再次安装会沿用这些数据；不再需要时删除这两处即可）"
  fi
  rm -f "$SELF"
}

# ---------------------------------------------------------------- management
cmd_reset_password() {
  local user="" r2fa=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --username) user="$2"; shift 2 ;;
      --reset-2fa) r2fa=1; shift ;;
      -y | --yes) ASSUME_YES=1; shift ;;
      *) die "未知参数 $1" ;;
    esac
  done
  need_root; installed || die "面板未安装"
  if [ -z "$user" ]; then
    as_panel admin list 2>/dev/null
    user="$(ask "要重置的管理员用户名" "$(as_panel admin list 2>/dev/null | awk 'NR==2{print $1}')")"
  fi
  [ "$r2fa" -eq 1 ] || ! optional "同时关闭该管理员的两步验证（2FA）吗？" || r2fa=1
  local args=(admin reset-password --username "$user" --random)
  [ "$r2fa" -eq 1 ] && args+=(--reset-2fa)
  local out; out="$(as_panel "${args[@]}")" || die "重置失败"
  ok "已重置 $user 的密码（该管理员的登录会话已全部失效）"
  echo "  新密码    $(echo "$out" | sed -n 's/^password: //p')"
}

cmd_info() {
  installed || { echo "面板未安装。安装：mahiru install"; return; }
  local st; st="$(svc_state)"
  echo "${B}Mahiru 面板${N}"
  echo "  版本      $(cur_version)"
  echo "  状态      $( [ "$st" = active ] && echo "${G}运行中${N}" || echo "${R}${st:-未运行}${N}")"
  echo "  地址      $(site_value public_url)"
  echo "  监听      $(sed -n 's/^listen: *//p' "$CONF" | tr -d '"')$(tls_on && echo "（HTTPS）")"
  if tls_on; then
    local pin; pin="$(as_panel tls pin 2>/dev/null || true)"
    [ -n "$pin" ] && echo "  证书指纹  $pin"
  fi
  echo "  Agent     $(agent_version | grep . || echo "${Y}没有 Agent 程序（运行 mahiru update）${N}")"
  echo "  数据目录  $DATA"
  local link; link="$(as_panel setup-token 2>/dev/null || true)"
  if [ -n "$link" ]; then
    echo "  ${Y}尚未初始化${N}  设置链接：$link"
  else
    echo "  管理员："
    as_panel admin list 2>/dev/null | sed 's/^/    /'
  fi
}

cmd_port() {
  need_root; installed || die "面板未安装"
  local p="${1:-}"
  [ -n "$p" ] || p="$(ask "新的面板端口" "$(default_port)")"
  [[ "$p" =~ ^[0-9]+$ ]] && [ "$p" -ge 1 ] && [ "$p" -le 65535 ] || die "端口无效"
  local old; old="$(listen_port)"
  [ "$p" = "$old" ] && { ok "端口没有变化"; return; }
  port_free "$p" || die "端口 $p 已被占用"
  warn "已安装的 Agent 记录的是旧地址，修改后需要在服务器页重新生成安装命令重新安装 Agent。"
  confirm "确定把面板端口从 $old 改为 $p 吗？" n || { echo "已取消"; return; }
  local bhost; bhost="$(listen_host)"
  sed -i "s|^listen: .*|listen: \"${bhost}:$p\"|" "$CONF"
  local url; url="$(site_value public_url)"
  if [[ "$url" == *":$old" ]]; then as_panel site --public-url "${url%:$old}:$p" >/dev/null; fi
  svc "$SVC" restart
  wait_ready && ok "面板端口已改为 $p，地址 $(site_value public_url)" || die "面板没有启动，请查看日志：mahiru log"
  firewall_hint "$p"
  echo "  ${D}云服务器请在安全组放行 TCP $p。${N}"
}

cmd_url() {
  need_root; installed || die "面板未安装"
  local u="${1:-}"
  [ -n "$u" ] || u="$(ask "新的面板公网地址（例如 https://panel.example.com）" "$(site_value public_url)")"
  as_panel site --public-url "$u" >/dev/null || die "地址无效"
  svc "$SVC" restart && wait_ready || die "面板没有启动，请查看日志：mahiru log"
  ok "面板地址已改为 $u（订阅链接与新的 Agent 安装命令使用它）"
}

# panel_log LINES [follow]: the service log (systemd) or the panel's log file
panel_log() {
  if [ "$INIT" = systemd ]; then
    if [ -n "${2:-}" ]; then journalctl -u "$SVC" -n "$1" -f --no-pager; else journalctl -u "$SVC" -n "$1" --no-pager; fi
  else
    local f="$LOGDIR/panel.log"
    [ -s "$f" ] || f="$LOGDIR/stdout.log"
    if [ -n "${2:-}" ]; then tail -n "$1" -f "$f"; else tail -n "$1" "$f"; fi
  fi
}
cmd_log() {
  if interactive; then panel_log 100 follow; else panel_log 200; fi
}

cmd_backup() {
  need_root; installed || die "面板未安装"
  as_panel backup create && ok "备份完成（目录 $DATA/backups）"
}

menu() {
  while true; do
    clear 2>/dev/null || true
    local st ver
    if installed; then st="$(svc_state)"; ver="$(cur_version)"; fi
    echo "${B}┌───────────────────────────────────────┐${N}"
    echo "${B}│${N}          Mahiru 面板管理               ${B}│${N}"
    echo "${B}└───────────────────────────────────────┘${N}"
    if installed; then
      echo "  版本 ${ver}   状态 $( [ "$st" = active ] && echo "${G}运行中${N}" || echo "${R}${st:-未运行}${N}")"
      echo "  地址 $(site_value public_url)"
    else
      echo "  ${Y}面板未安装${N}"
    fi
    echo
    echo "  ${G}1.${N} 安装面板          ${G}2.${N} 更新面板与 Agent"
    echo "  ${G}3.${N} 卸载面板          ${G}4.${N} 重置管理员密码"
    echo "  ${G}5.${N} 面板信息          ${G}6.${N} 修改面板端口"
    echo "  ${G}7.${N} 修改面板地址      ${G}8.${N} 启动 / 停止 / 重启"
    echo "  ${G}9.${N} 查看日志          ${G}10.${N} 立即备份"
    echo "  ${G}0.${N} 退出"
    echo
    local c; read -r -p "请选择: " c </dev/tty || exit 0
    echo
    case "$c" in
      1) (cmd_install) || true ;;
      2) (cmd_update) || true ;;
      3) (cmd_uninstall) || true; installed || [ -f "$SELF" ] || exit 0 ;;
      4) (cmd_reset_password) || true ;;
      5) (cmd_info) || true ;;
      6) (cmd_port) || true ;;
      7) (cmd_url) || true ;;
      8)
        echo "  1) 启动  2) 停止  3) 重启"
        case "$(ask "选择" 3)" in
          1) svc "$SVC" start && { wait_ready && ok "已启动" || { panel_log 30 >&2 || true; warn "面板未就绪（/readyz 超时），请检查上方日志"; }; } ;;
          2) svc "$SVC" stop && ok "已停止" ;;
          *) svc "$SVC" restart && { wait_ready && ok "已重启" || { panel_log 30 >&2 || true; warn "面板未就绪（/readyz 超时），请检查上方日志"; }; } ;;
        esac || true ;;
      9) (cmd_log) || true ;;
      10) (cmd_backup) || true ;;
      0 | q | exit) exit 0 ;;
      *) warn "无效选项" ;;
    esac
    echo
    read -r -p "按回车返回菜单…" _ </dev/tty || exit 0
  done
}

main() {
  # -y / --yes works with every subcommand
  local args=() x
  for x in "$@"; do
    case "$x" in -y | --yes) ASSUME_YES=1 ;; *) args+=("$x") ;; esac
  done
  set -- "${args[@]+"${args[@]}"}"
  local cmd="${1:-}"
  [ $# -gt 0 ] && shift
  case "$cmd" in
    "") if [ -t 0 ] || [ -e /dev/tty ]; then need_root; menu; else cmd_install -y; fi ;;
    menu) need_root; menu ;;
    install) cmd_install "$@" ;;
    update | upgrade) cmd_update "$@" ;;
    panel-update) cmd_panel_update ;;
    update-watch) cmd_update_watch ;;
    units) need_root; installed && write_update_units ;;
    agents) cmd_agents "$@" ;;
    uninstall | remove) cmd_uninstall "$@" ;;
    reset-password | passwd) cmd_reset_password "$@" ;;
    info | status) cmd_info ;;
    start | stop | restart)
      need_root; svc "$SVC" "$cmd"
      if [ "$cmd" != stop ] && ! wait_ready; then
        panel_log 30 >&2 || true
        die "面板未就绪（/readyz 超时），请检查上方日志或运行 mahiru log"
      fi
      ok "已$(case "$cmd" in start) echo 启动 ;; stop) echo 停止 ;; *) echo 重启 ;; esac)" ;;
    log | logs) cmd_log ;;
    backup) cmd_backup ;;
    port) cmd_port "$@" ;;
    url) cmd_url "$@" ;;
    version) installed && cur_version || echo "未安装" ;;
    -h | --help | help) sed -n '2,17p' "$0" 2>/dev/null || true ;;
    *) die "未知命令 $cmd（mahiru help 查看用法）" ;;
  esac
}

main "$@"
