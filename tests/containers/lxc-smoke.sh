#!/usr/bin/env bash
# lxc-smoke.sh DIST: install the panel and agents for real in LXC containers
# (CI, as root on an Ubuntu runner): a Debian container (systemd) and an
# Alpine container (OpenRC), unprivileged unless LXC_PRIVILEGED=1.
#   1. panel in Debian, from DIST (mahiru-panel-linux-*, SHA256SUMS, agent/)
#   2. agents in Debian and Alpine with the panel's own install command;
#      both servers come online and report their container and init system
#   3. panel in Alpine (OpenRC services: panel and update watcher)
set -euo pipefail
DIST="$(cd "$1" && pwd)"
SRC="$(cd "$(dirname "$0")/../.." && pwd)"
WORK="$(mktemp -d)"

fail() {
  echo "FAIL: $*" >&2
  { lxc-ls -f; ip -br addr; systemctl --no-pager status lxc-net | tail -5; } >&2 2>/dev/null || true
  for c in deb alp; do
    echo "---- $c state" >&2
    lxc-info -n "$c" >&2 2>/dev/null || true
    lxc-attach -n "$c" -- sh -c 'ip -br addr; cat /etc/resolv.conf; (systemctl is-system-running; systemctl --failed --no-pager) 2>/dev/null; rc-status 2>/dev/null | head -20' >&2 2>/dev/null || true
  done
  for c in deb alp; do
    echo "---- $c" >&2
    lxc-attach -n "$c" -- sh -c 'tail -n 40 /var/log/mahiru/panel.log /var/log/mahiru/stdout.log /var/log/mahiru-agent.log 2>/dev/null; journalctl -u mahiru-panel -u mahiru-agent -n 40 --no-pager 2>/dev/null' >&2 || true
  done
  exit 1
}
inc() { local c="$1"; shift; lxc-attach -n "$c" --clear-env --set-var PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin -- "$@"; }

# ---- containers
if [ "${LXC_PRIVILEGED:-0}" != 1 ]; then
  grep -q '^root:100000:' /etc/subuid || echo 'root:100000:65536' >>/etc/subuid
  grep -q '^root:100000:' /etc/subgid || echo 'root:100000:65536' >>/etc/subgid
fi
cat >"$WORK/lxc.conf" <<EOF
lxc.net.0.type = veth
lxc.net.0.link = lxcbr0
lxc.net.0.flags = up
# like Proxmox's nesting=1 (its default for new containers): a current
# systemd (Debian 13) cannot set up its own services without it
lxc.apparmor.profile = generated
lxc.apparmor.allow_nesting = 1
EOF
[ "${LXC_PRIVILEGED:-0}" = 1 ] || printf 'lxc.idmap = u 0 100000 65536\nlxc.idmap = g 0 100000 65536\n' >>"$WORK/lxc.conf"
alpine="$(lxc-create -n probe -t download -- --list -d alpine -a amd64 2>/dev/null | awk '$1=="alpine" && $2 ~ /^3\.[0-9]+$/ {print $2}' | sort -V | tail -1)"
[ -n "$alpine" ] || alpine=3.21
echo "images: debian trixie, alpine $alpine"
lxc-create -n deb -f "$WORK/lxc.conf" -t download -- -d debian -r trixie -a amd64 >/dev/null
lxc-create -n alp -f "$WORK/lxc.conf" -t download -- -d alpine -r "$alpine" -a amd64 >/dev/null
lxc-start -n deb && lxc-start -n alp
ip_of() { inc "$1" sh -c "ip -4 -o addr show eth0 2>/dev/null | awk '{print \$4}' | cut -d/ -f1"; }
for c in deb alp; do
  for _ in $(seq 1 120); do [ -n "$(ip_of $c)" ] && break; sleep 1; done
  [ -n "$(ip_of $c)" ] || fail "$c has no address"
done
DEB="$(ip_of deb)" ALP="$(ip_of alp)"
echo "deb $DEB · alp $ALP"
for c in deb alp; do echo "$c: $(inc $c sh -c 'cat /proc/1/environ | tr "\0" "\n" | grep ^container= || true')"; done

# ---- release files into the containers (through lxc-attach's stdin)
tar -C "$DIST" -czf "$WORK/dist.tgz" .
for c in deb alp; do
  inc "$c" sh -c 'mkdir -p /root/dist && cat >/root/mahiru.sh' <"$SRC/scripts/mahiru.sh" || fail "copy to $c"
  inc "$c" sh -c 'cat >/root/dist.tgz && tar -xzf /root/dist.tgz -C /root/dist' <"$WORK/dist.tgz" || fail "copy to $c"
done
inc deb sh -c 'export DEBIAN_FRONTEND=noninteractive; for i in 1 2 3 4 5; do apt-get update -qq && break; sleep 3; done; apt-get install -y -qq curl ca-certificates >/dev/null' || fail "apt in deb"

# ---- 1. panel in Debian (systemd)
out="$(inc deb sh -c "MAHIRU_FROM=/root/dist sh /root/mahiru.sh install --mode selfsigned --port 443 --host $DEB --username ciadmin -y" 2>&1)" || { echo "$out"; fail "panel install in deb"; }
PW="$(echo "$out" | sed 's/\x1b\[[0-9;]*m//g' | sed -n 's/^ *密码 *//p' | head -1)"
[ -n "$PW" ] || { echo "$out"; fail "no admin password"; }
[ "$(inc deb systemctl is-active mahiru-panel)" = active ] || fail "mahiru-panel not active (deb)"
inc deb systemctl is-enabled mahiru-update.path >/dev/null || fail "mahiru-update.path not enabled (deb)"
grep -q PrivateTmp "/var/lib/lxc/deb/rootfs/etc/systemd/system/mahiru-panel.service" 2>/dev/null && fail "sandboxing left in the container's unit"
echo "ok: panel on Debian in LXC (systemd)"

# ---- API helpers (host → panel in deb)
API="https://$DEB/api/v1"
JAR="$WORK/jar"
login=$(curl -sk -c "$JAR" -H 'Content-Type: application/json' -H "Origin: https://$DEB" -d "{\"username\":\"ciadmin\",\"password\":\"$PW\"}" "$API/auth/login")
CSRF="$(echo "$login" | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["admin"]["csrf_token"])')" || fail "login: $login"
api() { curl -sk -b "$JAR" -H 'Content-Type: application/json' -H "Origin: https://$DEB" -H "X-CSRF-Token: $CSRF" -X "$1" ${3:+-d "$3"} "$API/admin$2"; }
jget() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }

# ---- 2. agents in both containers, with the panel's install command
for c in deb alp; do
  sid="$(api POST /servers "{\"name\":\"ci-$c\"}" | jget 'd["data"]["id"]')"
  cmd="$(api POST "/servers/$sid/registration-token" '{}' | jget 'd["data"]["install_command"]')"
  inc "$c" sh -c "$cmd" >"$WORK/agent-$c.log" 2>&1 || { cat "$WORK/agent-$c.log"; fail "agent install in $c"; }
  echo "$sid" >"$WORK/sid-$c"
done
for c in deb alp; do
  sid="$(cat "$WORK/sid-$c")"
  for _ in $(seq 1 60); do
    st="$(api GET "/servers/$sid" | jget 'd["data"]["status"]')"
    [ "$st" = online ] && break
    sleep 2
  done
  [ "$st" = online ] || { cat "$WORK/agent-$c.log"; fail "agent in $c not online ($st)"; }
  caps="$(api GET "/servers/$sid" | jget '(d["data"]["capabilities"].get("init",""), d["data"]["capabilities"].get("container",""))')"
  echo "ok: agent in $c online, capabilities (init, container) = $caps"
  case "$c" in
    deb) echo "$caps" | grep -q "'systemd', 'lxc'" || fail "deb capabilities $caps" ;;
    alp) echo "$caps" | grep -q "'openrc', 'lxc'" || fail "alp capabilities $caps" ;;
  esac
done
inc alp rc-service mahiru-agent status >/dev/null || fail "mahiru-agent not running under OpenRC"
inc alp mahiru-node status | sed 's/\x1b\[[0-9;]*m//g'

# ---- 3. panel in Alpine (OpenRC)
out="$(inc alp sh -c "MAHIRU_FROM=/root/dist sh /root/mahiru.sh install --mode selfsigned --port 8443 --host $ALP --username ciadmin -y" 2>&1)" || { echo "$out"; fail "panel install in alp"; }
inc alp rc-service mahiru-panel status >/dev/null || fail "mahiru-panel not running under OpenRC"
inc alp rc-service mahiru-update status >/dev/null || fail "mahiru-update watcher not running"
code="$(curl -sk -o /dev/null -w '%{http_code}' "https://$ALP:8443/readyz")"
[ "$code" = 200 ] || fail "alpine panel readyz $code"
inc alp mahiru status | sed 's/\x1b\[[0-9;]*m//g' | head -8
echo "ok: panel on Alpine in LXC (OpenRC)"
echo "lxc smoke: all passed"
