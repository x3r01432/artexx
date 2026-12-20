#!/usr/bin/env bash
# ARTEX Docker deployment, smooth upgrade and safe rollback of public libraries.
# Loaded by install.sh and update.sh, compatible with macOS Bash 3.2 and Linux Bash 4/5.

DEPLOY_STATE_DIR="${ARTEX_DEPLOY_STATE_DIR:-.artex-deploy}"
DEPLOY_SNAP_DIR="${DEPLOY_STATE_DIR}/snapshots"
DEPLOY_MAX_SNAPSHOTS="${ARTEX_DEPLOY_MAX_SNAPSHOTS:-10}"
COMPOSE_FILE="${ARTEX_COMPOSE_FILE:-docker-compose.yml}"
HEALTH_CHECK_URL="${ARTEX_HEALTH_URL:-http://127.0.0.1:8787/api/health}"
HEALTH_CHECK_TIMEOUT="${ARTEX_HEALTH_TIMEOUT:-60}"

# ── Automatically select scripting language according to system time zone (zh/en; supports ARTEX_LANG explicit override)─────
detect_system_timezone(){
  local tz=""
  if [ -n "${TZ:-}" ]; then
    tz="${TZ#:}"
  elif [ -r /etc/timezone ]; then
    tz="$(tr -d ' \t\r\n' < /etc/timezone 2>/dev/null || true)"
  fi
  if [ -z "$tz" ] && [ -L /etc/localtime ]; then
    tz="$(readlink /etc/localtime 2>/dev/null || true)"
  fi
  if [ -z "$tz" ] && command -v timedatectl >/dev/null 2>&1; then
    tz="$(timedatectl show -p Timezone --value 2>/dev/null || true)"
  fi
  case "$tz" in
    *zoneinfo/*) tz="${tz#*zoneinfo/}" ;;
  esac
  printf '%s\n' "$tz"
}

detect_script_lang(){
  local override
  override="$(printf '%s' "${ARTEX_LANG:-}" | tr '[:upper:]' '[:lower:]')"
  case "$override" in
    zh|zh_*|zh-*) printf 'zh\n'; return 0 ;;
    en|en_*|en-*) printf 'en\n'; return 0 ;;
  esac

  local tz tz_lc
  tz="$(detect_system_timezone)"
  tz_lc="$(printf '%s' "$tz" | tr '[:upper:]' '[:lower:]')"
  case "$tz_lc" in
    asia/shanghai|asia/chongqing|asia/chungking|asia/harbin|asia/kashgar|asia/urumqi|\
    asia/hong_kong|asia/macau|asia/macao|asia/taipei|\
    prc|roc|hongkong|etc/gmt-8|cst-8|cst-8:*|hkt|hkt-8*)
      printf 'zh\n'
      return 0
      ;;
    "")
      local abbr offset
      abbr="$(date +%Z 2>/dev/null || true)"
      offset="$(date +%z 2>/dev/null || true)"
      if { [ "$abbr" = "CST" ] && [ "$offset" = "+0800" ]; } || [ "$abbr" = "HKT" ]; then
        printf 'zh\n'
        return 0
      fi
      ;;
  esac
  printf 'en\n'
}

ARTEX_SCRIPT_LANG="$(detect_script_lang)"

msg(){
  if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
    printf '%s' "$1"
  else
    printf '%s' "$2"
  fi
}

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*" >&2; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
info_l(){ info "$(msg "$1" "$2")"; }
ok_l(){   ok   "$(msg "$1" "$2")"; }
warn_l(){ warn "$(msg "$1" "$2")"; }
die_l(){  die  "$(msg "$1" "$2")"; }
ask(){
  local p="$1" d="${2:-}" a=""
  if [ "${ARTEX_NONINTERACTIVE:-0}" = "1" ]; then
    echo "$d"
    return 0
  fi
  read -rp "$p${d:+ [$d]}: " a
  echo "${a:-$d}"
}
ask_l(){
  ask "$(msg "$1" "$2")" "${3:-}"
}
is_yes(){
  case "${1:-}" in
    y|Y|yes|YES) return 0 ;;
    *) return 1 ;;
  esac
}
rand(){
  local n="${1:-24}"
  LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c "$n"
}

# ── .env safe reading and writing (does not rely on sed delimiter, supports path/URL/special characters)────────────
env_get(){
  local key="$1" file="${2:-.env}"
  [ -f "$file" ] || return 0
  awk -v k="$key" '
    index($0, k "=") == 1 {
      val = substr($0, length(k) + 2)
      sub(/\r$/, "", val)
      found = val
    }
    END {
      if (length(found) >= 2) {
        c1 = substr(found, 1, 1)
        c2 = substr(found, length(found), 1)
        if ((c1 == "\"" && c2 == "\"") || (c1 == "\x27" && c2 == "\x27")) {
          found = substr(found, 2, length(found) - 2)
        }
      }
      print found
    }
  ' "$file"
}

env_set(){
  local key="$1" val="$2" file="${3:-.env}" tmp
  umask 077
  [ -f "$file" ] || : > "$file"
  tmp="${file}.tmp.$$"
  awk -v k="$key" -v v="$val" '
    BEGIN { done = 0 }
    index($0, k "=") == 1 {
      if (!done) {
        print k "=" v
        done = 1
      }
      next
    }
    { print }
    END {
      if (!done) {
        print k "=" v
      }
    }
  ' "$file" > "$tmp"
  mv "$tmp" "$file"
}

env_ensure(){
  local key="$1" def="$2" file="${3:-.env}" cur
  cur="$(env_get "$key" "$file")"
  if [ -z "$cur" ]; then
    env_set "$key" "$def" "$file"
  fi
}

# ── Version label and container query ────────────────────────────────────────────────
normalize_tag(){
  local tag="${1:-}"
  if [ -z "$tag" ] || [ "$tag" = "standalone" ]; then
    echo "latest"
    return 0
  fi
  case "$tag" in
    *-standalone)
      echo "${tag%-standalone}"
      ;;
    *)
      echo "$tag"
      ;;
  esac
}

# Find the service container ID from the compose file.
find_service_cid(){
  local svc="$1" file="${2:-$COMPOSE_FILE}" cid=""
  if [ -n "$file" ] && [ -f "$file" ]; then
    cid="$(docker compose -f "$file" ps -a -q "$svc" 2>/dev/null | head -n 1 || true)"
    [ -n "$cid" ] && { echo "$cid"; return 0; }
  fi
  return 0
}

# ── Complete .env initialization and migration ─────────────────────────────────────────────
init_base_env(){
  local file="${1:-.env}"
  umask 077
  if [ ! -f "$file" ]; then
    if [ -f .env.example ]; then
      cp .env.example "$file"
    else
      : > "$file"
    fi
  fi
  local cur_pw
  cur_pw="$(env_get POSTGRES_PASSWORD "$file")"
  if [ -z "$cur_pw" ] || [ "$cur_pw" = "change-me-please" ]; then
    local pw
 pw="$(ask_l 'Postgres password (Enter to auto-generate)' 'Postgres password (Enter to auto-generate)' "$(rand 24)")"
    env_set POSTGRES_PASSWORD "$pw" "$file"
  fi
  mkdir -p ./data ./skills
}

is_rollback_image_ref(){
  case "${1:-}" in
    artex-rollback/*) return 0 ;;
    *) return 1 ;;
  esac
}

is_snapshot_tag(){
  case "${1:-}" in
    [0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]-[0-9][0-9][0-9][0-9][0-9][0-9]-*) return 0 ;;
    *) return 1 ;;
  esac
}

# Restore from the rollback fixed image (artex-rollback/*) to the upstream image warehouse/label, and ensure that it is executed again after the rollback
# ./update.sh --upgrade will not attempt to pull local artex-rollback/* tags from Docker Hub.
unpin_rollback_env(){
  local file="${1:-.env}" cur up
  cur="$(env_get ARTEX_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_IMAGE "$file")"
    env_set ARTEX_IMAGE "${up:-ruoji6/artex}" "$file"
  fi
  cur="$(env_get ARTEX_GATEWAY_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_GATEWAY_IMAGE "$file")"
    env_set ARTEX_GATEWAY_IMAGE "${up:-ruoji6/artex-gateway}" "$file"
  fi
  cur="$(env_get ARTEX_SANDBOX_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_SANDBOX_IMAGE "$file")"
    env_set ARTEX_SANDBOX_IMAGE "${up:-ruoji6/artex-sandbox:latest}" "$file"
  fi
  cur="$(env_get ARTEX_TAG "$file")"
  if is_snapshot_tag "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_TAG "$file")"
    env_set ARTEX_TAG "${up:-latest}" "$file"
  fi
}

# ── The sandbox network segment is automatically selected ──────────────────────────────────────────────────
# The default is 172.30.0.0/16; if it overlaps with the local network card, routing or existing Docker network, the first free alternative network segment will be automatically used.
# The alternative network segment avoids the Docker default address pool (172.17-172.31 / 192.168.0.0/16) and 100.64.0.0/10 (CGNAT/Tailscale).
ARTEX_DEFAULT_SANDBOX_SUBNET="172.30.0.0/16"
ARTEX_SANDBOX_SUBNET_CANDIDATES="${ARTEX_SANDBOX_SUBNET_CANDIDATES:-172.30.0.0/16 10.230.0.0/16 10.231.0.0/16 10.232.0.0/16 10.233.0.0/16 10.234.0.0/16 10.235.0.0/16 10.236.0.0/16 10.237.0.0/16 10.238.0.0/16 10.239.0.0/16}"

ipv4_to_int(){
  local o o1 o2 o3 o4 extra
  IFS=. read -r o1 o2 o3 o4 extra <<EOF
$1
EOF
  [ -z "$extra" ] || return 1
  for o in "$o1" "$o2" "$o3" "$o4"; do
    case "$o" in ''|*[!0-9]*) return 1 ;; esac
    [ "$o" -le 255 ] || return 1
  done
  echo $(( (o1 << 24) + (o2 << 16) + (o3 << 8) + o4 ))
}

int_to_ipv4(){
  local n="$1"
  echo "$(( (n >> 24) & 255 )).$(( (n >> 16) & 255 )).$(( (n >> 8) & 255 )).$(( n & 255 ))"
}

# Output "starting integer ending integer"; unprefixed length is treated as /32. Non-IPv4 returns non-zero.
cidr_range(){
  local cidr="$1" ip bits start size
  ip="${cidr%/*}"
  bits="${cidr#*/}"
  [ "$bits" != "$cidr" ] || bits=32
  case "$bits" in ''|*[!0-9]*) return 1 ;; esac
  [ "$bits" -le 32 ] || return 1
  start="$(ipv4_to_int "$ip")" || return 1
  size=$(( 1 << (32 - bits) ))
  start=$(( start / size * size ))
  echo "$start $(( start + size - 1 ))"
}

cidr_overlaps(){
  local ra rb a0 a1 b0 b1
  ra="$(cidr_range "$1")" || return 1
  rb="$(cidr_range "$2")" || return 1
  a0="${ra% *}"; a1="${ra#* }"; b0="${rb% *}"; b1="${rb#* }"
  [ "$a0" -le "$b1" ] && [ "$b0" -le "$a1" ]
}

cidr_first_host(){
  local r
  r="$(cidr_range "$1")" || return 1
  int_to_ipv4 $(( ${r% *} + 1 ))
}

# List the IPv4 network segments occupied by this machine: network card address, routing table, existing Docker network (excluding the sandbox network itself).
list_host_used_cidrs(){
  local exclude_net="${1:-}" id name subs s
  if command -v ip >/dev/null 2>&1; then
    ip -4 -o addr show 2>/dev/null | awk '{print $4}'
    ip -4 route show table all 2>/dev/null | awk '
      $1 ~ /^(local|broadcast|unreachable|blackhole|prohibit|throw|multicast|anycast|nat)$/ { print $2; next }
      $1 != "default" { print $1 }'
  fi
  if command -v docker >/dev/null 2>&1; then
    for id in $(docker network ls -q 2>/dev/null || true); do
      name="$(docker network inspect -f '{{.Name}}' "$id" 2>/dev/null || true)"
      [ -n "$name" ] && [ "$name" = "$exclude_net" ] && continue
      subs="$(docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}} {{end}}' "$id" 2>/dev/null || true)"
      for s in $subs; do printf '%s\n' "$s"; done
    done
  fi
}

ensure_sandbox_subnet(){
  local file="${1:-.env}" net cur_sub cur_gw existing e sub gw used cand u conflict picked=""
  net="$(env_get ARTEX_SANDBOX_NETWORK "$file")"; [ -n "$net" ] || net="artex-sandbox"

  # 1. The user has manually specified: respect the user configuration and only fill in the missing gateway address.
  cur_sub="$(env_get ARTEX_SANDBOX_SUBNET "$file")"
  if [ -n "$cur_sub" ]; then
    cur_gw="$(env_get ARTEX_SANDBOX_GATEWAY "$file")"
    if [ -z "$cur_gw" ] && gw="$(cidr_first_host "$cur_sub")"; then
      env_set ARTEX_SANDBOX_GATEWAY "$gw" "$file"
    fi
    return 0
  fi
  command -v docker >/dev/null 2>&1 || return 0

  # 2. The sandbox network already exists: Use the existing network segment to avoid the need to rebuild the network due to changing the network segment during upgrade.
  existing="$(docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}|{{.Gateway}} {{end}}' "$net" 2>/dev/null || true)"
  for e in $existing; do
    sub="${e%%|*}"; gw="${e#*|}"
    case "$sub" in *:*|"") continue ;; esac
    cidr_range "$sub" >/dev/null 2>&1 || continue
    [ -n "$gw" ] || gw="$(cidr_first_host "$sub")"
    if [ "$sub" != "$ARTEX_DEFAULT_SANDBOX_SUBNET" ] || [ "$gw" != "$(cidr_first_host "$ARTEX_DEFAULT_SANDBOX_SUBNET")" ]; then
      env_set ARTEX_SANDBOX_SUBNET "$sub" "$file"
      env_set ARTEX_SANDBOX_GATEWAY "$gw" "$file"
      ok_l "Inherit the network segment ${sub} of the existing sandbox network ${net} (gateway ${gw})" "Reusing existing sandbox network ${net} subnet ${sub} (gateway ${gw})"
    fi
    return 0
  done

  # 3. Create a new one: Select the first one from the candidate network segments that does not conflict with the local network.
  used="$(list_host_used_cidrs "$net")"
  for cand in $ARTEX_SANDBOX_SUBNET_CANDIDATES; do
    conflict=0
    for u in $used; do
      if cidr_overlaps "$cand" "$u"; then conflict=1; break; fi
    done
    if [ "$conflict" -eq 0 ]; then picked="$cand"; break; fi
  done
  if [ -z "$picked" ]; then
    warn_l "All candidate sandbox network segments conflict with the local network, and the default ${ARTEX_DEFAULT_SANDBOX_SUBNET} will be used; if startup fails, please set ARTEX_SANDBOX_SUBNET / ARTEX_SANDBOX_GATEWAY in .env" \
           "All candidate sandbox subnets overlap host networks; falling back to ${ARTEX_DEFAULT_SANDBOX_SUBNET}. If startup fails, set ARTEX_SANDBOX_SUBNET / ARTEX_SANDBOX_GATEWAY in .env"
    return 0
  fi
  if [ "$picked" != "$ARTEX_DEFAULT_SANDBOX_SUBNET" ]; then
    gw="$(cidr_first_host "$picked")"
    env_set ARTEX_SANDBOX_SUBNET "$picked" "$file"
    env_set ARTEX_SANDBOX_GATEWAY "$gw" "$file"
    warn_l "The default sandbox network segment ${ARTEX_DEFAULT_SANDBOX_SUBNET} conflicts with the existing network of this machine and has been automatically changed to ${picked} (gateway ${gw})." \
           "Default sandbox subnet ${ARTEX_DEFAULT_SANDBOX_SUBNET} overlaps an existing host network; switched to ${picked} (gateway ${gw})"
  fi
}

# Determine whether the version label is earlier than v0.3.36 (built-in authentication docker-proxy was introduced in v0.3.36).
tag_predates_builtin_docker_proxy(){
  local raw="${1#v}" major minor patch
  case "$raw" in
    ""|latest|main|dev|edge) return 1 ;;
  esac
  printf '%s' "$raw" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || return 1
  IFS=. read -r major minor patch <<EOF
$raw
EOF
  [ "$major" -lt 0 ] && return 0
  [ "$major" -gt 0 ] && return 1
  [ "$minor" -lt 3 ] && return 0
  [ "$minor" -gt 3 ] && return 1
  [ "$patch" -lt 36 ]
}

prepare_env_for_docker(){
  local tag="${1:-}" file="${2:-.env}"
  init_base_env "$file"
  unpin_rollback_env "$file"
  env_ensure ARTEX_IMAGE "ruoji6/artex" "$file"
  env_ensure ARTEX_GATEWAY_IMAGE "ruoji6/artex-gateway" "$file"
  env_ensure ARTEX_SANDBOX_IMAGE "ruoji6/artex-sandbox:latest" "$file"
  env_set ARTEX_SANDBOX_MODE "docker" "$file"
  env_ensure ARTEX_SANDBOX_TRANSPARENT "true" "$file"
  env_ensure ARTEX_SANDBOX_ALLOW_NET_RAW "true" "$file"
  ensure_sandbox_subnet "$file"

  # Docker selects default network and port publishing targets in alphabetical order by network name; the sandbox network name must come after artex-internal.
  local sbx_net_name
  sbx_net_name="$(env_get ARTEX_SANDBOX_NETWORK "$file")"
  if [ -n "$sbx_net_name" ] && [ "$(printf '%s\nartex-internal\n' "$sbx_net_name" | LC_ALL=C sort | head -n 1)" = "$sbx_net_name" ]; then
    warn_l "ARTEX_SANDBOX_NETWORK=${sbx_net_name} alphabetically precedes artex-internal, which will cause port 8787 to be forwarded to the sandbox network and inaccessible from the outside; please use a name that comes after it instead (such as the default artex-sandbox)" \
           "ARTEX_SANDBOX_NETWORK=${sbx_net_name} sorts before artex-internal, which makes Docker publish :8787 via the sandbox network (unreachable from outside); use a name that sorts after it (e.g. the default artex-sandbox)"
  fi

  local cur_data abs_data
  cur_data="$(env_get ARTEX_HOST_DATA_DIR "$file")"
  abs_data="$(pwd)/data"
  if [ -z "$cur_data" ] || [ "$cur_data" = "/path/to/ARTEX/data" ]; then
    env_set ARTEX_HOST_DATA_DIR "$abs_data" "$file"
    ok_l "ARTEX_HOST_DATA_DIR=${abs_data} is set" "Set ARTEX_HOST_DATA_DIR=${abs_data}"
  fi

  local cur_tok
  cur_tok="$(env_get ARTEX_GATEWAY_TOKEN "$file")"
  if [ -z "$cur_tok" ]; then
    env_set ARTEX_GATEWAY_TOKEN "$(rand 32)" "$file"
    ok_l "ARTEX_GATEWAY_TOKEN automatically generated" "Auto-generated ARTEX_GATEWAY_TOKEN"
  fi

  local cur_docker_tok
  cur_docker_tok="$(env_get ARTEX_DOCKER_PROXY_TOKEN "$file")"
  if [ -z "$cur_docker_tok" ]; then
    env_set ARTEX_DOCKER_PROXY_TOKEN "$(rand 32)" "$file"
    ok_l "ARTEX_DOCKER_PROXY_TOKEN automatically generated" "Auto-generated ARTEX_DOCKER_PROXY_TOKEN"
  fi

  # The non-superuser Postgres account password used by the control plane (created/synchronized by compose's postgres-roles).
  local cur_pg_app_pw
  cur_pg_app_pw="$(env_get ARTEX_PG_APP_PASSWORD "$file")"
  if [ -z "$cur_pg_app_pw" ]; then
    env_set ARTEX_PG_APP_PASSWORD "$(rand 32)" "$file"
    ok_l "ARTEX_PG_APP_PASSWORD has been automatically generated" "Auto-generated ARTEX_PG_APP_PASSWORD"
  fi

  local compose_uses_builtin_proxy=0
  if [ -f "$COMPOSE_FILE" ] && grep -Eq 'docker-proxy' "$COMPOSE_FILE" 2>/dev/null; then
    compose_uses_builtin_proxy=1
  fi
  if [ -n "$tag" ]; then
    local norm
    norm="$(normalize_tag "$tag")"
    if [ "$compose_uses_builtin_proxy" -eq 1 ] && tag_predates_builtin_docker_proxy "$norm"; then
      warn_l "The selected tag ${norm} is earlier than v0.3.36, and the image does not contain the built-in docker-proxy subcommand, which may cause the sandbox proxy container to fail to start." \
             "Requested tag ${norm} predates v0.3.36 (lacks built-in docker-proxy subcommand); docker-socket-proxy may fail to start."
    fi
    env_set ARTEX_TAG "$norm" "$file"
    ok_l "ARTEX_TAG set to ${norm}" "Set ARTEX_TAG=${norm}"
  else
    local cur_tag
    cur_tag="$(env_get ARTEX_TAG "$file")"
    case "$cur_tag" in
      ""|standalone|*-standalone)
        env_set ARTEX_TAG "$(normalize_tag "$cur_tag")" "$file"
        ;;
      *)
        if [ "$compose_uses_builtin_proxy" -eq 1 ] && tag_predates_builtin_docker_proxy "$cur_tag"; then
          env_set ARTEX_TAG "latest" "$file"
          warn_l "It is detected that the .env still has the old version tag ${cur_tag} fixed (without built-in authentication docker-proxy), and has automatically switched ARTEX_TAG=latest to complete the sandbox proxy upgrade." \
                 "Detected stale pinned ARTEX_TAG=${cur_tag} in .env (lacks built-in hardened docker-proxy); automatically switched ARTEX_TAG=latest."
        fi
        ;;
    esac
  fi
}

# When upgrading from a legacy root container to a non-root (uid 1000) sandbox, add write permissions to the existing workspace.
# Strictly skip symbolic links to prevent symbolic links from modifying host files out of bounds.
prepare_migrated_workspaces(){
  local data_dir="${1:-./data}" d use_sudo=0
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    use_sudo=1
  fi
  for d in "${data_dir}/tasks" "${data_dir}/sessions" "${data_dir}/ephemeral"; do
    [ -d "$d" ] || continue
    info_l "Calibrate migration directory write permissions (skip symbolic links): ${d}" "Fixing migrated workspace permissions (skipping symlinks): ${d}"
    if [ "$use_sudo" -eq 1 ]; then
      sudo find "$d" ! -type l -type d -exec chmod 0777 {} + 2>/dev/null || true
      sudo find "$d" ! -type l -type f -exec chmod a+rw {} + 2>/dev/null || true
      sudo find "$d" ! -type l -exec chown -h 1000:1000 {} + 2>/dev/null || true
    else
      find "$d" ! -type l -type d -exec chmod 0777 {} + 2>/dev/null || true
      find "$d" ! -type l -type f -exec chmod a+rw {} + 2>/dev/null || true
      if [ "$(id -u)" -eq 0 ]; then
        find "$d" ! -type l -exec chown -h 1000:1000 {} + 2>/dev/null || true
      fi
    fi
  done
}

# Docker deployment environment pre-check (Linux /dev/net/tun, etc.)
preflight_docker(){
  local os_name
  os_name="$(uname -s)"
  if [ "$os_name" != "Linux" ]; then
    warn_l "It is detected that the current host is ${os_name} (non-Linux). Transparent gateway (artex-gateway) requires Linux host network stack and /dev/net/tun." \
           "Detected host OS ${os_name} (non-Linux). The transparent gateway (artex-gateway) requires Linux host networking and /dev/net/tun."
    if [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ]; then
 is_yes "$(ask_l 'Continue deployment anyway? (y/n)' 'Continue deployment anyway? (y/n)' n)" || die_l "Undeployed" "Deployment cancelled"
    fi
    return 0
  fi
  if [ ! -e /dev/net/tun ]; then
    warn_l "The host does not find /dev/net/tun: artex-gateway may not be able to enable TUN mode when starting (please confirm that the kernel loads the tun module)." \
           "/dev/net/tun not found on host: artex-gateway may not enable TUN mode (ensure the tun kernel module is loaded)."
  fi
}

# Verify whether docker-compose.yml is a new version of the sandbox isolation topology (to prevent misuse of the old version 2 service orchestration causing silent fallback to local mode)
validate_sandbox_compose(){
  local file="${1:-$COMPOSE_FILE}" tag_hint="${2:-main}"
  [ -n "$tag_hint" ] && [ "$tag_hint" != "latest" ] || tag_hint="main"
  if [ ! -f "$file" ]; then
    die_l "Arrangement file not found: ${file}. Please synchronize the latest docker-compose.yml first and try again." \
          "Compose file not found: ${file}. Sync the latest docker-compose.yml first."
  fi
  if ! grep -Eq '^[[:space:]]*docker-socket-proxy:[[:space:]]*$' "$file" \
    || ! grep -Eq '^[[:space:]]*artex-gateway:[[:space:]]*$' "$file" \
    || ! grep -Eq 'ARTEX_SANDBOX_MODE' "$file"; then
    warn_l "It is detected that the current ${file} is an old version of single-container orchestration (missing docker-socket-proxy / artex-gateway / ARTEX_SANDBOX_MODE), and continuing to execute will cause it to remain in local mode after the upgrade." \
           "Detected legacy single-container ${file} (missing docker-socket-proxy / artex-gateway / ARTEX_SANDBOX_MODE); continuing would leave ARTEX in local mode."
    warn_l "Please update ${file} first and try again (for git deployment, please execute git pull --ff-only first; non-git deployment can be executed):" \
           "Update ${file} first and retry (run 'git pull --ff-only' for git clones, or for non-git deployments run):"
    printf '  cp %s %s.bak && curl -fsSL https://raw.githubusercontent.com/RuoJi6/ARTEX/%s/docker-compose.yml -o %s\n' \
      "$file" "$file" "$tag_hint" "$file" >&2
    die_l "The upgrade has been aborted to avoid misuse of older layout files." "Aborted to prevent running with an outdated compose file."
  fi
  if grep -Eq 'tecnativa/docker-socket-proxy' "$file" \
    || ! grep -Eq 'ARTEX_DOCKER_PROXY_TOKEN' "$file"; then
    warn_l "It is detected that the current ${file} still uses the old version of docker-socket-proxy configuration without authentication. Please synchronize the latest ${file} before upgrading." \
           "Detected outdated ${file} using unauthenticated docker-socket-proxy; sync the latest ${file} before upgrading."
    warn_l "Please update ${file} first and try again (for git deployment, please execute git pull --ff-only first; non-git deployment can be executed):" \
           "Update ${file} first and retry (run 'git pull --ff-only' for git clones, or for non-git deployments run):"
    printf '  cp %s %s.bak && curl -fsSL https://raw.githubusercontent.com/RuoJi6/ARTEX/%s/docker-compose.yml -o %s\n' \
      "$file" "$file" "$tag_hint" "$file" >&2
    die_l "The upgrade has been aborted to avoid inheriting an insecure Docker agent configuration." "Aborted to avoid running with an unhardened Docker proxy configuration."
  fi
  if awk '
    /^  docker-socket-proxy:[[:space:]]*$/ { in_dsp=1; next }
    in_dsp && (/^  [a-zA-Z0-9_-]+:[[:space:]]*$/ || /^[a-zA-Z0-9_-]+:[[:space:]]*$/) { in_dsp=0 }
    in_dsp && /^[[:space:]]+ports:[[:space:]]*$/ { bad=1 }
    in_dsp && /^[[:space:]]*-[[:space:]]*artex-sandbox[[:space:]]*$/ { bad=1 }
    in_dsp && /^[[:space:]]+artex-sandbox:[[:space:]]*$/ { bad=1 }
    END { exit(bad ? 0 : 1) }
  ' "$file"; then
    die_l "Security check failed: docker-socket-proxy in ${file} must not publish host ports (ports) or join the artex-sandbox network." \
          "Security check failed: docker-socket-proxy in ${file} must not publish host ports or join artex-sandbox."
  fi
}

# ── Running state management: stopping sandbox containers, transparent gateways and cleaning host rules ──────────────────
stop_sandbox_runtime(){
  local sbx_cids=""
  if command -v docker >/dev/null 2>&1; then
    sbx_cids="$(docker ps -q --filter "label=artex.sandbox.managed=true" 2>/dev/null || true)"
    if [ -n "$sbx_cids" ]; then
      info_l "Stop running sandbox tasks/session containers…" "Stopping running sandbox task/session containers..."
      # shellcheck disable=SC2086
      docker stop -t 10 $sbx_cids >/dev/null 2>&1 || true
    fi
    if [ -f "$COMPOSE_FILE" ]; then
      local gw_cid
      gw_cid="$(find_service_cid artex-gateway "$COMPOSE_FILE")"
      if [ -n "$gw_cid" ]; then
        info_l "Graceful stop of transparent proxy gateway artex-gateway (automatic cleanup of TUN and iptables rules)…" \
               "Gracefully stopping transparent gateway artex-gateway (cleaning up TUN & iptables rules)..."
        docker compose -f "$COMPOSE_FILE" stop -t 15 artex-gateway >/dev/null 2>&1 || true
      fi
    fi
  fi

  # Clean up any remaining host routing/iptables rules (for example, the gateway has been forcibly killed).
  if [ -x scripts/artex-sandbox-firewall.sh ]; then
    if [ "$(id -u)" -eq 0 ]; then
      ./scripts/artex-sandbox-firewall.sh --cleanup >/dev/null 2>&1 || true
    elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
      sudo ./scripts/artex-sandbox-firewall.sh --cleanup >/dev/null 2>&1 || true
    elif command -v ip >/dev/null 2>&1 && ip link show artex-tun0 >/dev/null 2>&1; then
      warn_l "Residual artex-tun0/policy routing on the host is detected. If you need to clean it, please execute: sudo ./scripts/artex-sandbox-firewall.sh --cleanup" \
             "Residual artex-tun0 / policy routing detected on host; to clean up run: sudo ./scripts/artex-sandbox-firewall.sh --cleanup"
    fi
  fi
}

# Apply host sandbox firewall rules: block artex-sandbox to artex-internal (including docker-socket-proxy:2375),
# :8787 Direct connection between management port and cloud metadata address. Automatically called after installation, upgrade, and rollback.
apply_sandbox_firewall(){
  local file="${1:-.env}"
  [ "${ARTEX_SKIP_FIREWALL:-0}" = "1" ] && return 0
  [ "$(uname -s)" = "Linux" ] || return 0
  [ -f scripts/artex-sandbox-firewall.sh ] || return 0
  command -v docker >/dev/null 2>&1 || return 0

  local sbx_net sbx_sub sbx_trans
  sbx_net="$(env_get ARTEX_SANDBOX_NETWORK "$file")"; [ -n "$sbx_net" ] || sbx_net="artex-sandbox"
  sbx_sub="$(env_get ARTEX_SANDBOX_SUBNET "$file")"
  sbx_trans="$(env_get ARTEX_SANDBOX_TRANSPARENT "$file")"; [ -n "$sbx_trans" ] || sbx_trans="true"

  local fw_cmd=(env "ARTEX_SANDBOX_NETWORK=${sbx_net}" "ARTEX_SANDBOX_TRANSPARENT=${sbx_trans}")
  [ -n "$sbx_sub" ] && fw_cmd+=("ARTEX_SANDBOX_SUBNET=${sbx_sub}")
  fw_cmd+=(sh ./scripts/artex-sandbox-firewall.sh)

  info_l "Apply sandbox to the host firewall isolation rules of the internal network…" "Applying host firewall isolation rules between sandbox and internal networks..."
  if [ "$(id -u)" -eq 0 ]; then
    if "${fw_cmd[@]}"; then
      ok_l "Sandbox firewall isolation rules applied" "Sandbox firewall isolation rules applied"
      return 0
    fi
  elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    if sudo "${fw_cmd[@]}"; then
      ok_l "Sandbox firewall isolation rules applied" "Sandbox firewall isolation rules applied"
      return 0
    fi
  elif command -v sudo >/dev/null 2>&1 && [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ] && [ -t 0 ]; then
    if sudo "${fw_cmd[@]}"; then
      ok_l "Sandbox firewall isolation rules applied" "Sandbox firewall isolation rules applied"
      return 0
    fi
  else
    warn_l "Currently, you are not root and do not have password-free sudo, so you cannot automatically write to the host firewall; please execute it manually: sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh" \
           "Not root and passwordless sudo unavailable; apply host firewall manually: sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh"
    return 0
  fi
  warn_l "Failed to apply sandbox firewall rules, please execute manually: sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh" \
         "Failed to apply sandbox firewall rules; run manually: sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh"
}

# ──Service Health Check────────────────────────────────────────────────────
wait_for_health(){
  local compose_file="$1" timeout_s="${2:-$HEALTH_CHECK_TIMEOUT}" url="${3:-$HEALTH_CHECK_URL}"
  local start_ts now_ts elapsed=0 cid="" state=""
  if [ "${ARTEX_SKIP_HEALTH:-0}" = "1" ]; then
    return 0
  fi
  start_ts="$(date +%s)"
  info_l "Waiting for service to be ready (${url}, timeout ${timeout_s}s)…" "Waiting for service readiness (${url}, timeout ${timeout_s}s)..."
  local http_code=""
  while [ "$elapsed" -lt "$timeout_s" ]; do
    # Mandatory --noproxy '*': The host is often configured with http_proxy/all_proxy. If the proxy is not bypassed,
    # The probe 127.0.0.1:8787 will be sent to the remote agent and will time out and trigger automatic rollback by mistake.
    # When HTTP Basic Auth is enabled, /api/health returns 401 (the process has been monitored normally), which is considered healthy;
    # 403/5xx/000 is still considered not ready to avoid misjudgment of the source of the sandbox or server failure.
    if command -v curl >/dev/null 2>&1; then
      http_code="$(curl --noproxy '*' -sS --max-time 3 -o /dev/null -w '%{http_code}' "$url" 2>/dev/null || true)"
      case "$http_code" in
        2??)
          ok_l "Health check passed: ${url}" "Health check passed: ${url}"
          return 0
          ;;
        401)
          ok_l "Health check passed (authentication enabled, HTTP 401): ${url}" "Health check passed (authentication enabled, HTTP 401): ${url}"
          return 0
          ;;
      esac
    fi
    cid="$(find_service_cid artex "$compose_file")"
    if [ -n "$cid" ]; then
      state="$(docker inspect --format '{{.State.Status}}' "$cid" 2>/dev/null || true)"
      if [ "$state" = "exited" ] || [ "$state" = "dead" ]; then
        warn_l "The artex container exited abnormally (state=${state})" "artex container exited unexpectedly (state=${state})"
        return 1
      fi
    fi
    now_ts="$(date +%s)"
    elapsed=$((now_ts - start_ts))
    [ "$elapsed" -lt "$timeout_s" ] || break
    sleep 2
    now_ts="$(date +%s)"
    elapsed=$((now_ts - start_ts))
  done
  warn_l "Waiting for ${url} ready timeout (${timeout_s}s)" "Timed out waiting for ${url} (${timeout_s}s)"
  return 1
}

# ── Snapshot and rollback engine ───────────────────────────────────────────────────
snapshot_tag_image(){
  local img_id="$1" rb_tag="$2"
  [ -n "$img_id" ] || return 1
  if docker image inspect "$img_id" >/dev/null 2>&1; then
    docker tag "$img_id" "$rb_tag" >/dev/null 2>&1 && return 0
  fi
  return 1
}

prune_old_snapshots(){
  local max="${1:-$DEPLOY_MAX_SNAPSHOTS}" count=0 dir="" snap_id=""
  [ -d "$DEPLOY_SNAP_DIR" ] || return 0
  # Keep the latest $max copies in reverse chronological order, clean up older snapshots and their local rollback labels
  for dir in $(ls -1dt "${DEPLOY_SNAP_DIR}"/*/ 2>/dev/null || true); do
    count=$((count + 1))
    if [ "$count" -gt "$max" ]; then
      snap_id="$(basename "$dir")"
      docker rmi "artex-rollback/artex:${snap_id}" "artex-rollback/gateway:${snap_id}" "artex-rollback/sandbox:${snap_id}" >/dev/null 2>&1 || true
      rm -rf "$dir"
    fi
  done
}

# Record the current deployment status (.env, running image exact ID + fixed rollback label, PG logical backup)
# Only output the snapshot ID to stdout for easy capture by the caller.
create_deploy_snapshot(){
  local reason="${1:-upgrade}" skip_db="${2:-0}"
  local ts snap_id snap_dir artex_cid gw_cid pg_cid
  local artex_ref="" artex_id="" artex_rb=""
  local gw_ref="" gw_id="" gw_rb=""
  local sbx_ref="" sbx_id="" sbx_rb=""
  local has_pg_dump="0"

  umask 077
  mkdir -p "$DEPLOY_SNAP_DIR"
  ts="$(date +%Y%m%d-%H%M%S)"
  snap_id="${ts}-${reason}"
  snap_dir="${DEPLOY_SNAP_DIR}/${snap_id}"
  mkdir -p "$snap_dir"

  [ -f .env ] && cp .env "${snap_dir}/dot.env"
  local snap_compose_src="$COMPOSE_FILE"
  # The non-git upgrade command will first back up the old compose to docker-compose.yml.bak and then download the new version of compose;
  # If the currently running docker-socket-proxy is still the old version of tecnativa image, but the workspace compose has been switched to
  # Built-in docker-proxy, the snapshot must retain the old compose in .bak, otherwise rolling back to the old artex image will result in no
  # Crash when starting docker-proxy subcommand.
  if [ -f "${COMPOSE_FILE}.bak" ] && [ -f "$COMPOSE_FILE" ] && command -v docker >/dev/null 2>&1; then
    local dsp_cid="" dsp_img=""
    dsp_cid="$(find_service_cid docker-socket-proxy "$COMPOSE_FILE")"
    if [ -n "$dsp_cid" ]; then
      dsp_img="$(docker inspect --format '{{.Config.Image}}' "$dsp_cid" 2>/dev/null || true)"
    fi
    if printf '%s' "$dsp_img" | grep -qi 'tecnativa/docker-socket-proxy' \
       && grep -q 'docker-proxy' "$COMPOSE_FILE" \
       && grep -qi 'tecnativa/docker-socket-proxy' "${COMPOSE_FILE}.bak"; then
      snap_compose_src="${COMPOSE_FILE}.bak"
    fi
  fi
  [ -f "$snap_compose_src" ] && cp "$snap_compose_src" "${snap_dir}/docker-compose.yml"
  if command -v docker >/dev/null 2>&1; then
    artex_cid="$(find_service_cid artex)"
    if [ -n "$artex_cid" ]; then
      artex_ref="$(docker inspect --format '{{.Config.Image}}' "$artex_cid" 2>/dev/null || true)"
      artex_id="$(docker inspect --format '{{.Image}}' "$artex_cid" 2>/dev/null || true)"
      if snapshot_tag_image "$artex_id" "artex-rollback/artex:${snap_id}"; then
        artex_rb="artex-rollback/artex:${snap_id}"
      fi
    fi

    gw_cid="$(find_service_cid artex-gateway "$COMPOSE_FILE")"
    if [ -n "$gw_cid" ]; then
      gw_ref="$(docker inspect --format '{{.Config.Image}}' "$gw_cid" 2>/dev/null || true)"
      gw_id="$(docker inspect --format '{{.Image}}' "$gw_cid" 2>/dev/null || true)"
      if snapshot_tag_image "$gw_id" "artex-rollback/gateway:${snap_id}"; then
        gw_rb="artex-rollback/gateway:${snap_id}"
      fi
    fi

    sbx_ref="$(env_get ARTEX_SANDBOX_IMAGE .env)"
    [ -n "$sbx_ref" ] || sbx_ref="ruoji6/artex-sandbox:latest"
    if docker image inspect "$sbx_ref" >/dev/null 2>&1; then
      sbx_id="$(docker image inspect --format '{{.Id}}' "$sbx_ref" 2>/dev/null || true)"
      if snapshot_tag_image "$sbx_id" "artex-rollback/sandbox:${snap_id}"; then
        sbx_rb="artex-rollback/sandbox:${snap_id}"
      fi
    fi
    if [ "$skip_db" != "1" ]; then
      pg_cid="$(find_service_cid postgres)"
      if [ -n "$pg_cid" ] && [ "$(docker inspect --format '{{.State.Running}}' "$pg_cid" 2>/dev/null || true)" = "true" ]; then
        local pg_user pg_db
        pg_user="$(env_get POSTGRES_USER .env)"; [ -n "$pg_user" ] || pg_user="artex"
        pg_db="$(env_get POSTGRES_DB .env)"; [ -n "$pg_db" ] || pg_db="artex"
        if docker exec "$pg_cid" pg_dump --no-owner --no-privileges -U "$pg_user" -d "$pg_db" 2>/dev/null | gzip > "${snap_dir}/postgres.sql.gz"; then
          if [ -s "${snap_dir}/postgres.sql.gz" ]; then
            has_pg_dump="1"
          else
            rm -f "${snap_dir}/postgres.sql.gz"
          fi
        else
          rm -f "${snap_dir}/postgres.sql.gz"
        fi
      fi
    fi
  fi

  cat > "${snap_dir}/meta.env" <<META
SNAP_ID=${snap_id}
SNAP_TIME=${ts}
SNAP_REASON=${reason}
ARTEX_IMAGE_REF=${artex_ref}
ARTEX_IMAGE_ID=${artex_id}
ARTEX_ROLLBACK_TAG=${artex_rb}
GATEWAY_IMAGE_REF=${gw_ref}
GATEWAY_IMAGE_ID=${gw_id}
GATEWAY_ROLLBACK_TAG=${gw_rb}
SANDBOX_IMAGE_REF=${sbx_ref}
SANDBOX_IMAGE_ID=${sbx_id}
SANDBOX_ROLLBACK_TAG=${sbx_rb}
HAS_PG_DUMP=${has_pg_dump}
META
  printf '%s\n' "$snap_id" > "${DEPLOY_STATE_DIR}/latest"
  prune_old_snapshots "$DEPLOY_MAX_SNAPSHOTS"
  echo "$snap_id"
}

list_deploy_snapshots(){
  if [ ! -d "$DEPLOY_SNAP_DIR" ]; then
    info_l "There is no deployment snapshot yet (it will be automatically generated before upgrading)" "No deployment snapshots found (created automatically before upgrades)"
    return 0
  fi
  local found=0 dir snap_id img pg reason
  for dir in $(ls -1dt "${DEPLOY_SNAP_DIR}"/*/ 2>/dev/null || true); do
    [ -f "${dir}/meta.env" ] || continue
    found=1
    snap_id="$(env_get SNAP_ID "${dir}/meta.env")"
    img="$(env_get ARTEX_IMAGE_REF "${dir}/meta.env")"
    pg="$(env_get HAS_PG_DUMP "${dir}/meta.env")"
    reason="$(env_get SNAP_REASON "${dir}/meta.env")"
    if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
      printf '  - %s [Image: %s] [DB backup: %s] [Source: %s]\n' \
        "$snap_id" "${img:-unknown}" "$([ "$pg" = "1" ] && echo "have" || echo "none")" "${reason:-?}"
    else
      printf '  - %s  [image: %s]  [DB backup: %s]  [reason: %s]\n' \
        "$snap_id" "${img:-unknown}" "$([ "$pg" = "1" ] && echo "yes" || echo "no")" "${reason:-?}"
    fi
  done
  if [ "$found" -eq 0 ]; then
    info_l "No deployment snapshot yet" "No deployment snapshots found"
  fi
}

# Restore the local rollback image in the snapshot to the corresponding target label to ensure 100% accurate rollback even if :latest has been overwritten or is offline.
restore_snapshot_images(){
  local meta="$1"
  local artex_rb artex_ref gw_rb gw_ref sbx_rb sbx_ref
  artex_rb="$(env_get ARTEX_ROLLBACK_TAG "$meta")"
  artex_ref="$(env_get ARTEX_IMAGE_REF "$meta")"
  gw_rb="$(env_get GATEWAY_ROLLBACK_TAG "$meta")"
  gw_ref="$(env_get GATEWAY_IMAGE_REF "$meta")"
  sbx_rb="$(env_get SANDBOX_ROLLBACK_TAG "$meta")"
  sbx_ref="$(env_get SANDBOX_IMAGE_REF "$meta")"

  # First save the non-rollback upstream warehouse and labels to ensure that executing ./update.sh --upgrade again after rollback can correctly switch back to the upstream mirror.
  local orig_img orig_tag orig_gw orig_sbx
  orig_img="$(env_get ARTEX_IMAGE .env)"
  orig_tag="$(env_get ARTEX_TAG .env)"
  orig_gw="$(env_get ARTEX_GATEWAY_IMAGE .env)"
  orig_sbx="$(env_get ARTEX_SANDBOX_IMAGE .env)"
  if [ -n "$orig_img" ] && ! is_rollback_image_ref "$orig_img"; then
    env_set ARTEX_UPSTREAM_IMAGE "$orig_img" .env
  fi
  if [ -n "$orig_tag" ] && ! is_snapshot_tag "$orig_tag"; then
    env_set ARTEX_UPSTREAM_TAG "$orig_tag" .env
  fi
  if [ -n "$orig_gw" ] && ! is_rollback_image_ref "$orig_gw"; then
    env_set ARTEX_UPSTREAM_GATEWAY_IMAGE "$orig_gw" .env
  fi
  if [ -n "$orig_sbx" ] && ! is_rollback_image_ref "$orig_sbx"; then
    env_set ARTEX_UPSTREAM_SANDBOX_IMAGE "$orig_sbx" .env
  fi

  if [ -n "$artex_rb" ] && docker image inspect "$artex_rb" >/dev/null 2>&1; then
    if [ -n "$artex_ref" ] && ! is_rollback_image_ref "$artex_ref"; then
      docker tag "$artex_rb" "$artex_ref" >/dev/null 2>&1 || true
    fi
    env_set ARTEX_IMAGE "${artex_rb%:*}" .env
    env_set ARTEX_TAG "${artex_rb##*:}" .env
    ok_l "Bound local precise rollback image: ${artex_rb} (original image: ${artex_ref:-unknown})" \
         "Pinned local rollback image: ${artex_rb} (original: ${artex_ref:-unknown})"
  elif [ -n "$artex_ref" ]; then
    local repo="${artex_ref%:*}" tag="${artex_ref##*:}"
    if [ "$repo" != "$artex_ref" ] && [ -n "$tag" ]; then
      env_set ARTEX_IMAGE "$repo" .env
      env_set ARTEX_TAG "$tag" .env
    fi
  fi

  local cur_tag
  cur_tag="$(env_get ARTEX_TAG .env)"
  if [ -n "$gw_rb" ] && docker image inspect "$gw_rb" >/dev/null 2>&1; then
    if [ -n "$gw_ref" ] && ! is_rollback_image_ref "$gw_ref"; then
      docker tag "$gw_rb" "$gw_ref" >/dev/null 2>&1 || true
    fi
    env_set ARTEX_GATEWAY_IMAGE "${gw_rb%:*}" .env
    # artex-rollback/artex and artex-rollback/gateway share the same :<snap_id> tag and do not conflict with each other.
    if [ -n "$cur_tag" ] && [ "$cur_tag" != "${gw_rb##*:}" ]; then
      docker tag "$gw_rb" "${gw_rb%:*}:${cur_tag}" >/dev/null 2>&1 || true
    fi
  elif is_snapshot_tag "$cur_tag"; then
    # There is no gateway image in the snapshot (for example, the upgrade from an old version without a gateway failed): Try the existing ones on this machine in sequence.
    # The current target version, latest, and any local gateway image prevent compose from pulling/building non-existent snapshot tags.
    local gw_repo="${orig_gw:-ruoji6/artex-gateway}" fallback_gw="" cand
    is_rollback_image_ref "$gw_repo" && gw_repo="ruoji6/artex-gateway"
    for cand in \
      "$( [ -n "$orig_tag" ] && ! is_snapshot_tag "$orig_tag" && printf '%s:%s' "$gw_repo" "$orig_tag" )" \
      "${gw_repo}:latest" \
      "$(docker images --format '{{.Repository}}:{{.Tag}}' "$gw_repo" 2>/dev/null | grep -v ':<none>$' | head -n 1 || true)"; do
      [ -n "$cand" ] || continue
      if docker image inspect "$cand" >/dev/null 2>&1; then fallback_gw="$cand"; break; fi
    done
    if [ -n "$fallback_gw" ]; then
      docker tag "$fallback_gw" "artex-rollback/gateway:${cur_tag}" >/dev/null 2>&1 || true
      env_set ARTEX_GATEWAY_IMAGE "artex-rollback/gateway" .env
      ok_l "There is no gateway image in the snapshot. When rolling back, use the existing ${fallback_gw} on the machine instead." \
           "Snapshot has no gateway image; using local ${fallback_gw} for rollback"
    else
      warn_l "There is no gateway image in the snapshot, and the machine cannot find the available artex-gateway image. The gateway may not be started." \
             "Snapshot has no gateway image and no local artex-gateway image was found; the gateway may fail to start"
    fi
  fi

  if [ -n "$sbx_rb" ] && docker image inspect "$sbx_rb" >/dev/null 2>&1; then
    if [ -n "$sbx_ref" ] && ! is_rollback_image_ref "$sbx_ref"; then
      docker tag "$sbx_rb" "$sbx_ref" >/dev/null 2>&1 || true
    fi
    env_set ARTEX_SANDBOX_IMAGE "$sbx_rb" .env
  fi
}

restore_postgres_dump(){
  local dump_gz="$1" compose_file="$2"
  [ -f "$dump_gz" ] || die_l "Database backup does not exist in snapshot: ${dump_gz}" "Database backup not found in snapshot: ${dump_gz}"
  local pg_cid pg_user pg_db
  pg_cid="$(find_service_cid postgres "$compose_file")"
  [ -n "$pg_cid" ] || die_l "Running postgres container not found, database backup cannot be restored" "No running postgres container found; cannot restore database backup"
  pg_user="$(env_get POSTGRES_USER .env)"; [ -n "$pg_user" ] || pg_user="artex"
  pg_db="$(env_get POSTGRES_DB .env)"; [ -n "$pg_db" ] || pg_db="artex"

  info_l "Stop artex and restore PostgreSQL snapshot (${dump_gz})…" "Stopping artex and restoring PostgreSQL snapshot (${dump_gz})..."
  docker compose -f "$compose_file" stop artex >/dev/null 2>&1 || true
  docker exec "$pg_cid" psql -U "$pg_user" -d postgres -v ON_ERROR_STOP=1 \
    -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='${pg_db}' AND pid <> pg_backend_pid();" >/dev/null 2>&1 || true
  docker exec "$pg_cid" psql -U "$pg_user" -d "$pg_db" -v ON_ERROR_STOP=1 \
    -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;" >/dev/null
  gzip -dc "$dump_gz" | docker exec -i "$pg_cid" psql -U "$pg_user" -d "$pg_db" -v ON_ERROR_STOP=1 >/dev/null
  ok_l "PostgreSQL snapshot recovery completed" "PostgreSQL snapshot restored"
}

rollback_to_snapshot(){
  local snap_id="${1:-}" restore_db="${2:-0}"
  if [ -z "$snap_id" ]; then
    [ -f "${DEPLOY_STATE_DIR}/latest" ] || die_l "No rollbackable deployment snapshot found (${DEPLOY_STATE_DIR}/latest does not exist)" \
                                                 "No rollback snapshot found (${DEPLOY_STATE_DIR}/latest does not exist)"
    snap_id="$(cat "${DEPLOY_STATE_DIR}/latest")"
  fi
  local snap_dir="${DEPLOY_SNAP_DIR}/${snap_id}"
  local meta="${snap_dir}/meta.env"
  [ -f "$meta" ] || die_l "Snapshot does not exist: ${snap_id} (can be viewed using ./update.sh --list-snapshots)" \
                          "Snapshot not found: ${snap_id} (run ./update.sh --list-snapshots to list snapshots)"

  info_l "Starting rollback to snapshot ${snap_id}…" "Rolling back to snapshot ${snap_id}..."

  stop_sandbox_runtime

  if [ -f .env ]; then
    cp .env "${DEPLOY_STATE_DIR}/env.before-rollback.$(date +%Y%m%d-%H%M%S)" 2>/dev/null || true
  fi
  if [ -f "${snap_dir}/dot.env" ]; then
    cp "${snap_dir}/dot.env" .env
    chmod 600 .env 2>/dev/null || true
  fi
  if [ -f "${snap_dir}/docker-compose.yml" ]; then
    cp "${snap_dir}/docker-compose.yml" "$COMPOSE_FILE"
  fi

  env_set ARTEX_SANDBOX_MODE "docker" .env
  if [ -f "$COMPOSE_FILE" ] && grep -Eq 'ARTEX_DOCKER_PROXY_TOKEN' "$COMPOSE_FILE"; then
    env_ensure ARTEX_DOCKER_PROXY_TOKEN "$(rand 32)" .env
  fi
  if [ -f "$COMPOSE_FILE" ] && grep -Eq 'ARTEX_PG_APP_PASSWORD' "$COMPOSE_FILE"; then
    env_ensure ARTEX_PG_APP_PASSWORD "$(rand 32)" .env
  fi
  restore_snapshot_images "$meta"

  if [ "$restore_db" = "1" ]; then
    docker compose -f "$COMPOSE_FILE" up -d postgres
    restore_postgres_dump "${snap_dir}/postgres.sql.gz" "$COMPOSE_FILE"
  fi

  info_l "Start service (${COMPOSE_FILE} --remove-orphans)…" "Starting services (${COMPOSE_FILE} --remove-orphans)..."
  # The rollback only uses the existing image on the local machine and does not try to build in the deployment directory (non-git deployment does not have a Dockerfile).
  docker compose -f "$COMPOSE_FILE" up -d --remove-orphans --no-build

  if wait_for_health "$COMPOSE_FILE"; then
    apply_sandbox_firewall .env
    ok_l "Rollback completed → http://localhost:8787" "Rollback complete -> http://localhost:8787"
  else
    die_l "If the health check fails after rollback, please execute docker compose -f ${COMPOSE_FILE} logs --tail=80 artex to troubleshoot" \
          "Health check failed after rollback; check logs: docker compose -f ${COMPOSE_FILE} logs --tail=80 artex"
  fi
}

# ── Pull and start the service ───────────────────────────────────────────────────
# Get the target platform of the native Docker daemon (such as linux/amd64, linux/arm64).
docker_target_platform(){
  local plat arch
  plat="$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}' 2>/dev/null || true)"
  case "$plat" in
    ""|"/"|*"<no value>"*) ;;
    */*) printf '%s\n' "$plat"; return 0 ;;
  esac
  arch="$(uname -m 2>/dev/null || true)"
  case "$arch" in
    x86_64|amd64)  printf 'linux/amd64\n' ;;
    aarch64|arm64) printf 'linux/arm64\n' ;;
    armv7l)        printf 'linux/arm/v7\n' ;;
    *)             printf 'linux/%s\n' "$arch" ;;
  esac
}

# List all images involved in this deployment (compose service image + sandbox image), keeping the order and removing duplication.
resolve_deploy_images(){
  local compose_file="${1:-$COMPOSE_FILE}" env_file="${2:-.env}"
  local imgs="" sbx_img pg_img artex_img gw_img artex_tag
  if [ -f "$compose_file" ] && command -v docker >/dev/null 2>&1; then
    imgs="$(docker compose -f "$compose_file" config --images 2>/dev/null | sed '/^[[:space:]]*$/d' || true)"
  fi
  if [ -z "$imgs" ]; then
    artex_img="$(env_get ARTEX_IMAGE "$env_file")"; [ -n "$artex_img" ] || artex_img="ruoji6/artex"
    gw_img="$(env_get ARTEX_GATEWAY_IMAGE "$env_file")"; [ -n "$gw_img" ] || gw_img="ruoji6/artex-gateway"
    artex_tag="$(env_get ARTEX_TAG "$env_file")"; [ -n "$artex_tag" ] || artex_tag="latest"
    pg_img=""
    if [ -f "$compose_file" ]; then
      pg_img="$(awk '
        /^services:[[:space:]]*$/ { in_s=1; next }
        in_s && /^[^[:space:]]/ { in_s=0 }
        in_s && /^  postgres:[[:space:]]*$/ { in_pg=1; next }
        in_pg && /^  [^[:space:]]/ { in_pg=0 }
        in_pg && /^[[:space:]]+image:[[:space:]]*/ {
          sub(/^[[:space:]]+image:[[:space:]]*/, "")
          gsub(/["'\''[:space:]]/, "")
          print; exit
        }
      ' "$compose_file" 2>/dev/null || true)"
    fi
    [ -n "$pg_img" ] || pg_img="postgres:16-alpine"
    imgs="$(printf '%s\n%s:%s\n%s:%s\n' "$pg_img" "$artex_img" "$artex_tag" "$gw_img" "$artex_tag")"
  fi
  sbx_img="$(env_get ARTEX_SANDBOX_IMAGE "$env_file")"
  [ -n "$sbx_img" ] || sbx_img="ruoji6/artex-sandbox:latest"
  printf '%s\n%s\n' "$imgs" "$sbx_img" | awk 'NF && !seen[$0]++'
}

# Returns the sha256:... digests (one per line) from the native image's RepoDigests.
# Returns non-zero if the image does not exist on this machine.
local_image_repo_digests(){
  local img="$1" raw
  raw="$(docker image inspect --format '{{range .RepoDigests}}{{.}}{{"\n"}}{{end}}' "$img" 2>/dev/null)" || return 1
  printf '%s\n' "$raw" | awk -F'@' 'NF>=2 && $2 ~ /^sha256:[0-9a-fA-F]+$/ { print tolower($2) }' | awk '!seen[$0]++'
}

# Query the remote image list summary (without pulling the image layer).
# The output looks like:
#   manifest:sha256:... (top-level manifest list/OCI Index digest, or manifest digest matching native platform)
#   config:sha256:... (configuration summary when manifest inspect -v falls back)
# If it cannot be found, it returns non-zero, and the caller will conservatively fall back to executing docker pull.
remote_image_digests(){
  local img="$1" platform out parsed
  platform="$(docker_target_platform)"

  # Prioritize using docker buildx imagetools inspect (non-experimental feature, directly returns the top-level Index/Manifest Digest and sub-platform summary).
  if out="$(docker buildx imagetools inspect "$img" 2>/dev/null)" && [ -n "$out" ]; then
    parsed="$(printf '%s\n' "$out" | awk -v target="$platform" '
      /^Digest:[[:space:]]*sha256:[0-9a-fA-F]+/ {
        print "manifest:" tolower($2)
        next
      }
      /^[[:space:]]*$/ {
        cur = ""
        next
      }
      /^[[:space:]]+Name:[[:space:]]*.*@sha256:[0-9a-fA-F]+/ {
        cur = $0
        sub(/^.*@/, "", cur)
        sub(/[[:space:]].*$/, "", cur)
        cur = tolower(cur)
        next
      }
      /^[[:space:]]+Platform:[[:space:]]*/ && cur != "" {
        p = $2
        if (p == target || (target == "linux/arm64" && p == "linux/arm64/v8")) {
          print "manifest:" cur
        }
        cur = ""
        next
      }
    ' | awk '!seen[$0]++')"
    if [ -n "$parsed" ]; then
      printf '%s\n' "$parsed"
      return 0
    fi
  fi

  # Fallback: Try docker manifest inspect -v when the buildx plugin is not installed.
  if out="$(DOCKER_CLI_EXPERIMENTAL=enabled docker manifest inspect -v "$img" 2>/dev/null)" && [ -n "$out" ]; then
    parsed="$(printf '%s\n' "$out" | awk -v target="$platform" '
      function emit() {
        if (desc == "" && cfg == "") return
        if ((os == "" && arch == "") || (os "/" arch) == target) {
          if (desc != "") print "manifest:" tolower(desc)
          if (cfg != "")  print "config:" tolower(cfg)
        }
      }
      /"Ref":[[:space:]]*"/ {
        emit()
        desc=""; cfg=""; os=""; arch=""; sec=""
        next
      }
      /"Descriptor":[[:space:]]*\{/ { sec="desc"; next }
      /"platform":[[:space:]]*\{/   { sec="plat"; next }
      /"config":[[:space:]]*\{/     { sec="cfg";  next }
      /"layers":[[:space:]]*\[/     { sec="other"; next }
      /"digest":[[:space:]]*"sha256:[0-9a-fA-F]+"/ {
        val = $0
        sub(/^.*"digest":[[:space:]]*"/, "", val)
        sub(/".*$/, "", val)
        if (sec == "desc" && desc == "") desc = val
        else if (sec == "cfg" && cfg == "") cfg = val
        next
      }
      sec == "plat" && /"os":[[:space:]]*"/ {
        val = $0; sub(/^.*"os":[[:space:]]*"/, "", val); sub(/".*$/, "", val); os = val; next
      }
      sec == "plat" && /"architecture":[[:space:]]*"/ {
        val = $0; sub(/^.*"architecture":[[:space:]]*"/, "", val); sub(/".*$/, "", val); arch = val; next
      }
      END { emit() }
    ' | awk '!seen[$0]++')"
    if [ -n "$parsed" ]; then
      printf '%s\n' "$parsed"
      return 0
    fi
  fi

  return 1
}

# Determine whether the local image and the remote manifest summary are consistent: if they are consistent, return 0 (the pull can be skipped), otherwise return 1.
image_is_up_to_date(){
  local img="$1" local_digests local_id remote_entries entry kind val
  local_digests="$(local_image_repo_digests "$img")" || return 1
  [ -n "$local_digests" ] || return 1
  local_id="$(docker image inspect --format '{{.Id}}' "$img" 2>/dev/null | tr '[:upper:]' '[:lower:]' || true)"

  remote_entries="$(remote_image_digests "$img")" || return 1
  [ -n "$remote_entries" ] || return 1

  while IFS= read -r entry; do
    [ -n "$entry" ] || continue
    kind="${entry%%:*}"
    val="${entry#*:}"
    case "$kind" in
      manifest)
        if printf '%s\n' "$local_digests" | grep -Fqx "$val"; then
          return 0
        fi
        ;;
      config)
        if [ -n "$local_id" ] && [ "$local_id" = "$val" ]; then
          return 0
        fi
        ;;
    esac
  done <<EOF
$remote_entries
EOF
  return 1
}

pull_image_if_changed(){
  local img="$1"
  if image_is_up_to_date "$img"; then
    info_l "Image summary remains unchanged, skip pulling: ${img}" "Image digest unchanged; skipping pull: ${img}"
    return 0
  fi
  info_l "Pull the image: ${img}…" "Pulling image: ${img}..."
  docker pull "$img"
}

pull_docker_images(){
  local images img
  if [ "${ARTEX_SKIP_PULL:-0}" = "1" ]; then
    info_l "Image pull skipped (ARTEX_SKIP_PULL=1)" "Skipped image pull (ARTEX_SKIP_PULL=1)"
    return 0
  fi
  images="$(resolve_deploy_images "$COMPOSE_FILE" .env)"
  while IFS= read -r img; do
    [ -n "$img" ] || continue
    pull_image_if_changed "$img"
  done <<EOF
$images
EOF
}

# Check whether the internal network (artex-internal) is consistent with the core service container network mount:
#   - Any core services (postgres/docker-socket-proxy/artex) are still hanging on the old *_artex-internal or *-artex-internal network
#   - Missing fixed name artex-internal network for any core service
#   - docker-socket-proxy is not running or the docker-socket-proxy DNS alias is missing on artex-internal
# Returns 0 when any condition is met, prompting compose to use --force-recreate to rebuild the container (the data volume remains unchanged).
needs_internal_network_recreate(){
  local file="${1:-$COMPOSE_FILE}" svc cid nets status aliases
  command -v docker >/dev/null 2>&1 || return 1
  grep -Eq '^[[:space:]]*name:[[:space:]]*artex-internal[[:space:]]*$' "$file" 2>/dev/null || return 1
  for svc in postgres docker-socket-proxy artex; do
    cid="$(find_service_cid "$svc" "$file")"
    [ -n "$cid" ] || continue
    nets="$(docker inspect --format '{{range $k, $_ := .NetworkSettings.Networks}}{{$k}} {{end}}' "$cid" 2>/dev/null || true)"
    [ -n "$nets" ] || continue
    case " $nets " in
      *"_artex-internal "*|*"-artex-internal "*) return 0 ;;
    esac
    case " $nets " in
      *" artex-internal "*) ;;
      *) return 0 ;;
    esac
    if [ "$svc" = "docker-socket-proxy" ]; then
      status="$(docker inspect --format '{{.State.Status}}' "$cid" 2>/dev/null || true)"
      if [ -n "$status" ] && [ "$status" != "running" ]; then
        return 0
      fi
      aliases="$(docker inspect --format '{{with index .NetworkSettings.Networks "artex-internal"}}{{range .Aliases}}{{.}} {{end}}{{end}}' "$cid" 2>/dev/null || true)"
      if [ -n "$aliases" ]; then
        case " $aliases " in
          *" docker-socket-proxy "*) ;;
          *) return 0 ;;
        esac
      fi
    fi
  done
  return 1
}

# Verify that the artex container can resolve and authenticate access to docker-socket-proxy:2375 on artex-internal.
verify_sandbox_proxy_network(){
  local file="${1:-$COMPOSE_FILE}" artex_cid dsp_cid dsp_status dsp_nets artex_nets tok code
  [ "${ARTEX_SKIP_HEALTH:-0}" = "1" ] && return 0
  command -v docker >/dev/null 2>&1 || return 0
  grep -Eq '^[[:space:]]*docker-socket-proxy:[[:space:]]*$' "$file" 2>/dev/null || return 0

  artex_cid="$(find_service_cid artex "$file")"
  dsp_cid="$(find_service_cid docker-socket-proxy "$file")"
  if [ -z "$artex_cid" ] || [ -z "$dsp_cid" ]; then
    warn_l "Running artex or docker-socket-proxy container not found" "Missing running artex or docker-socket-proxy container"
    return 1
  fi
  dsp_status="$(docker inspect --format '{{.State.Status}}' "$dsp_cid" 2>/dev/null || true)"
  if [ -n "$dsp_status" ] && [ "$dsp_status" != "running" ]; then
    warn_l "docker-socket-proxy container is not running (state=${dsp_status})" "docker-socket-proxy container is not running (state=${dsp_status})"
    return 1
  fi
  if grep -Eq '^[[:space:]]*name:[[:space:]]*artex-internal[[:space:]]*$' "$file" 2>/dev/null; then
    dsp_nets="$(docker inspect --format '{{range $k, $_ := .NetworkSettings.Networks}}{{$k}} {{end}}' "$dsp_cid" 2>/dev/null || true)"
    artex_nets="$(docker inspect --format '{{range $k, $_ := .NetworkSettings.Networks}}{{$k}} {{end}}' "$artex_cid" 2>/dev/null || true)"
    if [ -n "$dsp_nets" ]; then
      case " $dsp_nets " in
        *" artex-internal "*) ;;
        *)
          warn_l "docker-socket-proxy is not connected to the artex-internal network (currently: ${dsp_nets})" "docker-socket-proxy is not attached to artex-internal (current: ${dsp_nets})"
          return 1
          ;;
      esac
    fi
    if [ -n "$artex_nets" ]; then
      case " $artex_nets " in
        *" artex-internal "*) ;;
        *)
          warn_l "artex is not connected to the artex-internal network (currently: ${artex_nets})" "artex is not attached to artex-internal (current: ${artex_nets})"
          return 1
          ;;
      esac
    fi
  fi

  tok="$(env_get ARTEX_DOCKER_PROXY_TOKEN .env)"
  local curl_args=(--noproxy '*' -sS --max-time 3 -o /dev/null -w '%{http_code}')
  if [ -n "$tok" ]; then
    curl_args+=(-H "X-Artex-Docker-Token: ${tok}")
  fi
  code="$(docker exec "$artex_cid" curl "${curl_args[@]}" http://docker-socket-proxy:2375/_ping 2>/dev/null || true)"
  if [ "$code" != "200" ]; then
    warn_l "artex cannot resolve or connect docker-socket-proxy:2375 (HTTP ${code:-000})" \
           "artex cannot resolve or reach docker-socket-proxy:2375 (HTTP ${code:-000})"
    return 1
  fi
  ok_l "Sandbox proxy network and DNS connectivity verification passed (docker-socket-proxy:2375)" \
       "Sandbox proxy DNS & network connectivity verified (docker-socket-proxy:2375)"
  return 0
}

# Clean up the old <project>_artex-internal orphan network that no longer has any containers mounted after migration.
cleanup_legacy_internal_networks(){
  local net cnt
  command -v docker >/dev/null 2>&1 || return 0
  for net in $(docker network ls --format '{{.Name}}' 2>/dev/null | awk '$0 != "artex-internal" && $0 ~ /[_-]artex-internal$/ {print}'); do
    cnt="$(docker network inspect -f '{{len .Containers}}' "$net" 2>/dev/null || echo 1)"
    if [ "$cnt" = "0" ]; then
      docker network rm "$net" >/dev/null 2>&1 || true
    fi
  done
}

deploy_with_rollback(){
  local snap_id="${1:-}"

  pull_docker_images
  local up_args=(-d --remove-orphans)
  if needs_internal_network_recreate "$COMPOSE_FILE"; then
    info_l "Internal network detected or docker-socket-proxy mount needs to be migrated to fixed network artex-internal, rebuild service container to remount network (data volumes remain unchanged)…" \
           "Detected internal network / docker-socket-proxy attachment drift; recreating service containers onto fixed artex-internal (data volumes preserved)..."
    up_args+=(--force-recreate)
  fi
  info_l "Start service (${COMPOSE_FILE})…" "Starting services (${COMPOSE_FILE})..."
  local ok_deploy=1
  if ! docker compose -f "$COMPOSE_FILE" up "${up_args[@]}" || ! wait_for_health "$COMPOSE_FILE"; then
    ok_deploy=0
  elif ! verify_sandbox_proxy_network "$COMPOSE_FILE"; then
    warn_l "Detected sandbox proxy network parsing exception, try to force rebuild docker-socket-proxy and artex to fix..." \
           "Detected sandbox proxy DNS/network mismatch; recreating docker-socket-proxy and artex to repair..."
    if ! docker compose -f "$COMPOSE_FILE" up -d --remove-orphans --force-recreate docker-socket-proxy artex \
      || ! wait_for_health "$COMPOSE_FILE" \
      || ! verify_sandbox_proxy_network "$COMPOSE_FILE"; then
      ok_deploy=0
    fi
  fi
  if [ "$ok_deploy" -ne 1 ]; then
    if [ -n "$snap_id" ] && [ -f "${DEPLOY_SNAP_DIR}/${snap_id}/meta.env" ]; then
      warn_l "Automatically rolling back to pre-operation snapshot ${snap_id}…" "Automatically rolling back to pre-upgrade snapshot ${snap_id}..."
      rollback_to_snapshot "$snap_id" 0
      die_l "It has been automatically rolled back to ${snap_id}. Please check the cause of the failure and try again." "Automatically rolled back to ${snap_id}; investigate the failure and retry"
    fi
    die_l "Startup failed, please check the log: docker compose -f ${COMPOSE_FILE} logs --tail=80 artex" \
          "Startup failed; check logs: docker compose -f ${COMPOSE_FILE} logs --tail=80 artex"
  fi
  cleanup_legacy_internal_networks
  apply_sandbox_firewall .env
}
