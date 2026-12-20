#!/usr/bin/env bash
# ARTEX upgrade and rollback script:
#   - Upgrade Docker deployment (retain pgdata / ./data / ./skills, compatible with old version automatic calibration directory permissions)
#   - Rollback to any historical deployment snapshot (local fixed image ID, offline/overwriting latest can also be rolled back with 100% accuracy; automatic rollback if health check fails)
#   - Local Go compilation update (automatic backup ./artex -> ./artex.old supports rollback)
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"
ARTEX_ORIG_ARGS=("$@")
# If the caller passes the proxy in uppercase HTTP_PROXY / HTTPS_PROXY / ALL_PROXY (such as the upgrade command copied from the console),
# Synchronize to the corresponding lowercase variables to ensure that tools such as curl / git that preferentially read lowercase variables take effect consistently.
[ -n "${HTTP_PROXY:-}" ] && export http_proxy="$HTTP_PROXY"
[ -n "${HTTPS_PROXY:-}" ] && export https_proxy="$HTTPS_PROXY"
[ -n "${ALL_PROXY:-}" ] && export all_proxy="$ALL_PROXY"

# shellcheck source=scripts/deploy-lib.sh
. ./scripts/deploy-lib.sh

is_managed_deploy_file(){
  case "$1" in
    update.sh|install.sh|reset-password.sh|start.sh|start.bat|build.sh|dev.sh|\
    docker-compose.yml|docker-compose.*.yml|Dockerfile|Dockerfile.*|.env.example|scripts/*)
      return 0
      ;;
    *)
      return 1
      ;;
  esac
}

# When git pull --ff-only is blocked only by local legacy deployment scripts/config files (changed or untracked) and the branch is not forked,
# First back up the conflict file to .artex-deploy/pull-backups/<ts>/, then overwrite it as the latest remote file and complete the fast-forward merge.
# If the branch has forked or there is a conflict with non-deployment source code files, it will never be overwritten, and a non-zero value will be returned and left to the caller for manual processing.
recover_git_pull_conflicts(){
  local upstream head_rev up_rev p
  upstream="$(git rev-parse --abbrev-ref --symbolic-full-name '@{u}' 2>/dev/null || true)"
  [ -n "$upstream" ] && git rev-parse --verify "$upstream" >/dev/null 2>&1 || return 1

  head_rev="$(git rev-parse HEAD 2>/dev/null || true)"
  up_rev="$(git rev-parse "$upstream" 2>/dev/null || true)"
  [ -n "$head_rev" ] && [ -n "$up_rev" ] && [ "$head_rev" != "$up_rev" ] || return 1
  git merge-base --is-ancestor "$head_rev" "$up_rev" 2>/dev/null || return 1

  local managed_conflicts=()
  local other_conflicts=()
  local collides
  while IFS= read -r -d '' p; do
    [ -n "$p" ] || continue
    collides=0
    if git cat-file -e "HEAD:${p}" 2>/dev/null; then
      if ! git diff --quiet HEAD -- "$p" 2>/dev/null \
         || ! git diff --cached --quiet HEAD -- "$p" 2>/dev/null; then
        collides=1
      fi
    else
      if [ -e "$p" ] || [ -L "$p" ] || ! git diff --cached --quiet HEAD -- "$p" 2>/dev/null; then
        collides=1
      fi
    fi
    if [ "$collides" -eq 1 ]; then
      if is_managed_deploy_file "$p"; then
        managed_conflicts+=("$p")
      else
        other_conflicts+=("$p")
      fi
    fi
  done < <(git diff --no-renames --name-only -z "$head_rev" "$up_rev" 2>/dev/null)

  if [ "${#other_conflicts[@]}" -gt 0 ]; then
    warn_l "The following non-deployment script files have local changes/conflicts and are not automatically overwritten to avoid losing changes: ${other_conflicts[*]}" \
           "Refusing to auto-overwrite non-deployment local changes/conflicts: ${other_conflicts[*]}"
    return 1
  fi
  [ "${#managed_conflicts[@]}" -gt 0 ] || return 1

  local ts backup_dir suffix=0 backed_up=0 compose_backed_up=0 dst_dir
  ts="$(date +%Y%m%d-%H%M%S)"
  backup_dir="${DEPLOY_STATE_DIR}/pull-backups/${ts}"
  while [ -e "$backup_dir" ]; do
    suffix=$((suffix + 1))
    backup_dir="${DEPLOY_STATE_DIR}/pull-backups/${ts}-${suffix}"
  done

  info_l "Detected local legacy deployment scripts/configuration blocking git pull, automatically backed up and overwritten updates..." \
         "Local deployment scripts/configs are blocking git pull; backing up and overwriting with upstream..."

  for p in "${managed_conflicts[@]}"; do
    if [ -e "$p" ] || [ -L "$p" ]; then
      dst_dir="${backup_dir}/$(dirname "$p")"
      ( umask 077; mkdir -p "$dst_dir" && cp -Rp "$p" "${backup_dir}/${p}" )
      backed_up=1
      case "$p" in
        docker-compose.yml|docker-compose.*.yml) compose_backed_up=1 ;;
      esac
    fi
  done

  for p in "${managed_conflicts[@]}"; do
    git reset -q HEAD -- "$p" 2>/dev/null || true
    if git cat-file -e "HEAD:${p}" 2>/dev/null; then
      git checkout -f HEAD -- "$p"
    else
      rm -rf -- "$p"
    fi
  done

  if ! git merge --ff-only "$upstream"; then
    if [ "$backed_up" -eq 1 ]; then
      for p in "${managed_conflicts[@]}"; do
        if [ -e "${backup_dir}/${p}" ] || [ -L "${backup_dir}/${p}" ]; then
          mkdir -p "$(dirname "$p")"
          rm -rf -- "$p"
          cp -Rp "${backup_dir}/${p}" "$p"
        fi
      done
    fi
    return 1
  fi

  if [ "$backed_up" -eq 1 ]; then
    ok_l "Old files have been backed up to ${backup_dir} and updated: ${managed_conflicts[*]}" \
         "Backed up overwritten files to ${backup_dir} and updated: ${managed_conflicts[*]}"
  else
    ok_l "The old deployment script has been overwritten and updated: ${managed_conflicts[*]}" \
         "Overwrote old deployment scripts and updated: ${managed_conflicts[*]}"
  fi
  if [ "$compose_backed_up" -eq 1 ]; then
    warn_l "If you have customized the host port or mount in the old docker-compose.yml, please refer to ${backup_dir}/docker-compose.yml to restore it as needed." \
           "If you customized host ports or mounts in docker-compose.yml, review ${backup_dir}/docker-compose.yml"
  fi
  return 0
}

sync_repo(){
  [ "${ARTEX_SKIP_GIT_PULL:-0}" = "1" ] && return 0
  [ -d .git ] && command -v git >/dev/null 2>&1 || { warn_l "Non-git working copy, skip git pull" "Not a git working tree; skipping git pull"; return 0; }
 is_yes "$(ask_l 'Pull latest code (git pull --ff-only)? (y/n)' 'Pull latest code (git pull --ff-only)? (y/n)' y)" || return 0
  local before after recovered=0
  before="$(git rev-parse HEAD 2>/dev/null || true)"
  if ! git pull --ff-only; then
    if recover_git_pull_conflicts; then
      recovered=1
    else
      warn_l "git pull failed to fast forward (there are local changes or branch forks) - please handle it manually and try again. This time, the current code will be used." \
             "git pull could not fast-forward (local changes or diverged branch) -- continuing with current files"
      return 0
    fi
  fi
  after="$(git rev-parse HEAD 2>/dev/null || true)"
  # This script and scripts/deploy-lib.sh have been read into memory before pulling; if they have changed after pulling,
  # Execute it again with the new script to ensure that this upgrade uses the new version of logic (restart only once to avoid loops).
  if [ -n "$before" ] && [ "$before" != "$after" ] && [ "${ARTEX_UPDATE_REEXEC:-0}" != "1" ] \
     && { [ "$recovered" -eq 1 ] || ! git diff --quiet "$before" "$after" -- update.sh scripts/deploy-lib.sh 2>/dev/null; }; then
    info_l "The upgrade script has been updated, use the new version of the script to re-execute..." "Upgrade scripts changed; re-running with the updated version..."
    local reexec_args=("${ARTEX_ORIG_ARGS[@]+"${ARTEX_ORIG_ARGS[@]}"}")
    # There are no action parameters when entering the interactive menu. Fill in the corresponding actions to avoid popping up the menu again after re-executing.
    if [ -n "${1:-}" ]; then
      case " ${reexec_args[*]+"${reexec_args[*]}"} " in
        *" --upgrade "*|*" --local "*) ;;
        *) reexec_args+=("$1") ;;
      esac
    fi
    ARTEX_UPDATE_REEXEC=1 ARTEX_SKIP_GIT_PULL=1 exec bash ./update.sh "${reexec_args[@]+"${reexec_args[@]}"}"
  fi
}

require_docker_env(){
  command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1 \
    || die_l "Docker / docker compose is not detected, please use ./install.sh to install and deploy first" \
             "docker / docker compose not found; run ./install.sh first"
  [ -f .env ] || die_l ".env not found, please run ./install.sh first to complete the first deployment" \
                       ".env not found; run ./install.sh for initial deployment"
}

# ── ① Docker upgrade (automatic snapshot + automatic rollback on failure)─────────────────────────────
update_docker(){
  local tag="${1:-}" skip_db="${2:-0}"
  require_docker_env
  preflight_docker

  if [ -z "$tag" ] && [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ]; then
 tag="$(ask_l 'Target image tag (Enter to keep .env / latest; e.g. v0.3.35)' 'Target image tag (Enter to keep .env / latest; e.g. v0.3.35)' '')"
  fi

  validate_sandbox_compose "$COMPOSE_FILE" "$tag"

  info_l "Creating pre-upgrade deployment snapshot (for automatic or manual rollback on failure)…" \
         "Creating pre-upgrade deployment snapshot (for auto-rollback or manual rollback)..."
  local snap_id
  snap_id="$(create_deploy_snapshot "upgrade" "$skip_db")"
  ok_l "Rollback snapshot created: ${snap_id}" "Created rollback snapshot: ${snap_id}"

  prepare_env_for_docker "$tag" .env
  prepare_migrated_workspaces ./data

  deploy_with_rollback "$snap_id"
  ok_l "Upgrade completed → http://localhost:8787" "Upgrade complete -> http://localhost:8787"
  info_l "If you need to roll back to the pre-upgrade state: ./update.sh --rollback ${snap_id}" \
         "To roll back to the previous state: ./update.sh --rollback ${snap_id}"
  info_l "View the logs: docker compose -f ${COMPOSE_FILE} logs -f artex" \
         "View logs: docker compose -f ${COMPOSE_FILE} logs -f artex"
}

# ── ④ Roll back to historical deployment snapshot ─────────────────────────────────────────────
interactive_rollback(){
  local snap_id="${1:-}" restore_db="${2:-0}"
  require_docker_env

  if [ -z "$snap_id" ]; then
 echo "$(msg 'Available rollback snapshots:' 'Available rollback snapshots:')"
    list_deploy_snapshots
    local latest=""
    [ -f "${DEPLOY_STATE_DIR}/latest" ] && latest="$(cat "${DEPLOY_STATE_DIR}/latest")"
    [ -n "$latest" ] || die_l "There are currently no deployment snapshots to roll back" "No rollback snapshots available"
 snap_id="$(ask_l 'Snapshot ID to roll back to (Enter for latest)' 'Snapshot ID to roll back to (Enter for latest)' "$latest")"
  fi

  local snap_dir="${DEPLOY_SNAP_DIR}/${snap_id}"
  [ -f "${snap_dir}/meta.env" ] || die_l "Snapshot does not exist: ${snap_id}" "Snapshot not found: ${snap_id}"

  if [ "$restore_db" != "1" ] && [ "$(env_get HAS_PG_DUMP "${snap_dir}/meta.env")" = "1" ] && [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ]; then
    warn_l "The current version is forward/backward compatible with the previous version database structure, and there is usually no need to overwrite the database." \
           "The database schema is forward/backward compatible; restoring the DB dump is usually unnecessary."
 if is_yes "$(ask_l 'Also overwrite and restore the database from snapshot postgres.sql.gz? (y/n)' 'Also overwrite and restore the database from snapshot postgres.sql.gz? (y/n)' n)"; then
      restore_db=1
    fi
  fi

  rollback_to_snapshot "$snap_id" "$restore_db"
}

# ── ⑤ Local compilation update ───────────────────────────────────────────────────
update_local(){
  command -v go >/dev/null 2>&1 || die_l "Go not detected (>=1.26): https://go.dev/dl/" \
                                         "Go (>=1.26) not found: https://go.dev/dl/"
  [ -f config.json ] || warn_l "config.json not found - if deploying for the first time, please use ./install.sh instead" \
                               "config.json not found -- run ./install.sh for initial setup"
  ok "Go: $(go version)"

  if [ -x ./artex ]; then
    cp ./artex ./artex.old
    ok_l "The current binary has been backed up → ./artex.old (if you need to roll back, you can execute mv ./artex.old ./artex and then restart)" \
         "Backed up current binary -> ./artex.old (to roll back: mv ./artex.old ./artex and restart)"
  fi

  if command -v npm >/dev/null 2>&1; then
    info_l "Rebuild front-end static products..." "Rebuilding static frontend assets..."
    ( cd web && npm ci && npm run build:static )
    rm -rf server/webui/dist && cp -r web/out server/webui/dist
    info_l "Recompile the embedded single binary..." "Rebuilding embedded single binary..."
    CGO_ENABLED=0 go build -tags embedui -trimpath -o artex ./cmd/artex
  else
    warn_l "npm not detected: Compile the backend without embedding the front end (the front end needs to be run separately npm run dev)" \
           "npm not found: building backend WITHOUT embedded frontend (run npm run dev separately)"
    CGO_ENABLED=0 go build -o artex ./cmd/artex
  fi
  ok_l "Compilation completed → ./artex" "Build complete -> ./artex"
  warn_l "Please restart the running artex process to take effect (the schema will be automatically migrated when restarting)" \
         "Please restart the running artex process to take effect (schema migrates automatically on startup)"
}

usage(){
  if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
    cat <<'USAGE'
Usage: ./update.sh [action] [options]

Action (if not passed, enter the interactive menu):
  --upgrade Upgrade Docker deployment (automatically create rollback snapshots)
  --rollback [SNAPSHOT_ID] Rollback to the latest or specified historical deployment snapshot
  --list-snapshots List all available deployment rollback snapshots
  --local local Go recompile update

Options:
  --tag <TAG> specifies the target image version tag (such as v0.3.34 / latest)
  --restore-db with --rollback simultaneously restores the PostgreSQL backup in the snapshot
  --no-db-backup Skip pg_dump when creating snapshots
  --skip-pull skip image pull
  --skip-git-pull skip git pull
  -y, --yes non-interactive mode
  -h, --help display this help
USAGE
  else
    cat <<'USAGE'
Usage: ./update.sh [action] [options]

Actions (opens interactive menu if omitted):
  --upgrade                  Upgrade Docker deployment (creates rollback snapshot)
  --rollback [SNAPSHOT_ID]   Roll back to the latest or specified snapshot
  --list-snapshots           List all available rollback snapshots
  --local                    Rebuild and update locally with Go

Options:
  --tag <TAG>                Target image tag (e.g. v0.3.34 / latest)
  --restore-db               With --rollback, also restore the snapshot PostgreSQL dump
  --no-db-backup             Skip pg_dump when creating a snapshot
  --skip-pull                Skip pulling Docker images
  --skip-git-pull            Skip git pull
  -y, --yes                  Non-interactive mode
  -h, --help                 Show this help
USAGE
  fi
}

ACTION=""
OPT_TAG=""
OPT_SNAP=""
OPT_RESTORE_DB=0
OPT_SKIP_DB=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --upgrade)        ACTION="upgrade" ;;
    --rollback)
      ACTION="rollback"
      if [ "${2:-}" != "" ] && [ "${2#-}" = "${2}" ]; then
        shift
        OPT_SNAP="$1"
      fi
      ;;
    --list-snapshots) ACTION="list-snapshots" ;;
    --local)          ACTION="local" ;;
    --tag)            shift; [ "$#" -gt 0 ] || die_l "--tag requires parameters" "--tag requires a value"; OPT_TAG="$1" ;;
    --restore-db)     OPT_RESTORE_DB=1 ;;
    --no-db-backup)   OPT_SKIP_DB=1 ;;
    --skip-pull)      export ARTEX_SKIP_PULL=1 ;;
    --skip-git-pull)  export ARTEX_SKIP_GIT_PULL=1 ;;
    -y|--yes)         export ARTEX_NONINTERACTIVE=1 ;;
    -h|--help)        usage; exit 0 ;;
    *)                die_l "Unknown parameter: $1 (use --help to view help)" "Unknown option: $1 (use --help for usage)" ;;
  esac
  shift
done

case "$ACTION" in
  upgrade)
    sync_repo --upgrade
    update_docker "$OPT_TAG" "$OPT_SKIP_DB"
    exit 0
    ;;
  rollback)
    interactive_rollback "$OPT_SNAP" "$OPT_RESTORE_DB"
    exit 0
    ;;
  list-snapshots)
    list_deploy_snapshots
    exit 0
    ;;
  local)
    sync_repo --local
    update_local
    exit 0
    ;;
esac

echo "=========================================="
echo "$(msg ' ARTEX Upgrade & Rollback' ' ARTEX Upgrade & Rollback')"
echo "$(msg ' 1) Docker upgrade (auto-creates rollback snapshot)' ' 1) Docker upgrade (auto-creates rollback snapshot)')"
echo "$(msg ' 2) Roll back to a historical deployment snapshot' ' 2) Roll back to a previous snapshot')"
echo "$(msg ' 3) Local update (rebuild with Go)' ' 3) Local update (rebuild with Go)')"
echo "=========================================="
case "$(ask_l 'Select' 'Select' 1)" in
  1) sync_repo --upgrade; update_docker "$OPT_TAG" "$OPT_SKIP_DB" ;;
  2) interactive_rollback "$OPT_SNAP" "$OPT_RESTORE_DB" ;;
  3) sync_repo --local; update_local ;;
  *) die_l "Invalid selection" "Invalid selection" ;;
esac
