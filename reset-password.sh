#!/usr/bin/env bash
# =============================================================================
# ARTEX administrator password reset script
#
# The login username is fixed to ARTEX; the password is stored in the database settings table with bcrypt hash.
# auth.password_hash key. After this script connects to the database, it uses pgcrypto to generate the bcrypt hash in the library.
# and writes back the key - fully compatible with backend login validation (golang.org/x/crypto/bcrypt).
#
# Two deployments:
#   local (default) - the host uses psql to connect to the database directly. Connection information is obtained in the following priority:
#                    Command line parameters > --dsn/$ARTEX_PG_DSN > database.* of config.json
#   docker - via `docker compose exec` (or `docker exec`) in postgres
#                    Execute psql in the container (compose does not expose 5432 to the host by default, so it is executed in the container).
#
# Usage examples:
#   ./reset-password.sh # Local, automatically read config.json/environment, enter new password interactively
#   ./reset-password.sh -p 'NewPass!' # Local, directly give the new password
#   ./reset-password.sh --dsn postgres://u:p@h:5432/artex
#   ./reset-password.sh -H 127.0.0.1 -P 5433 -U autopentest -W pass -d artex
#   ./reset-password.sh -m docker # docker deployment (read POSTGRES_* of .env)
#   ./reset-password.sh -m docker -c pg container name --exec docker
#
# Security: The new password is passed in via environment variable + psql \getenv (does not enter the process argv), and uses :'var'
# Automatic escaping (to prevent SQL injection); the database password is passed through PGPASSWORD and is not entered into argv.
# =============================================================================
set -euo pipefail

PASS_KEY="auth.password_hash"
BCRYPT_COST=10

MODE=""            # local | docker (empty = automatically determined)
DSN=""
HOST="" PORT="" USER="" DBPASS="" DBNAME="" SSLMODE=""
CONFIG=""
CONTAINER=""       # postgres service/container name in docker mode (default postgres)
EXEC_KIND=""       # compose | docker (which exec to use in docker mode; empty = automatic)
NEWPASS=""
ASSUME_YES=0

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
if [ -f "${SCRIPT_DIR}/scripts/deploy-lib.sh" ]; then
  # shellcheck source=scripts/deploy-lib.sh
  . "${SCRIPT_DIR}/scripts/deploy-lib.sh"
else
  ARTEX_SCRIPT_LANG="en"
  case "$(printf '%s' "${ARTEX_LANG:-${TZ:-}}" | tr '[:upper:]' '[:lower:]')" in
    zh*|*shanghai*|*chongqing*|*urumqi*|*hong_kong*|*macau*|*taipei*|prc|roc|cst-8*) ARTEX_SCRIPT_LANG="zh" ;;
  esac
  msg() { if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then printf '%s' "$1"; else printf '%s' "$2"; fi; }
fi

die() { echo "$(msg "Error: $*" "Error: $*")" >&2; exit 1; }
info() { echo "· $*" >&2; }
die_l() { die "$(msg "$1" "$2")"; }
info_l() { info "$(msg "$1" "$2")"; }

usage() {
  if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
    sed -n '2,25p' "$0" | sed 's/^# \{0,1\}//'
  else
    cat <<'USAGE'
=============================================================================
ARTEX Admin Password Reset Script

The login username is always ARTEX; the password is stored as a bcrypt hash
under settings key auth.password_hash. This script uses PostgreSQL pgcrypto
to generate a bcrypt hash compatible with golang.org/x/crypto/bcrypt.

Modes:
  local (default) -- Connect via local psql (CLI args > --dsn/$ARTEX_PG_DSN > config.json)
  docker          -- Run psql inside the postgres container via docker compose exec / docker exec

Examples:
  ./reset-password.sh
  ./reset-password.sh -p 'NewPass!'
  ./reset-password.sh --dsn postgres://u:p@h:5432/artex
  ./reset-password.sh -H 127.0.0.1 -P 5433 -U artex -W pass -d artex
  ./reset-password.sh -m docker
  ./reset-password.sh -m docker -c pg-container --exec docker
=============================================================================
USAGE
  fi
  exit 0
}
# ----Parameter analysis----------------------------------------------------------------
while [[ $# -gt 0 ]]; do
  case "$1" in
    -m|--mode)        MODE="${2:-}"; shift 2 ;;
    --dsn)            DSN="${2:-}"; shift 2 ;;
    -H|--host)        HOST="${2:-}"; shift 2 ;;
    -P|--port)        PORT="${2:-}"; shift 2 ;;
    -U|--user)        USER="${2:-}"; shift 2 ;;
    -W|--db-password) DBPASS="${2:-}"; shift 2 ;;
    -d|--dbname)      DBNAME="${2:-}"; shift 2 ;;
    --sslmode)        SSLMODE="${2:-}"; shift 2 ;;
    --config)         CONFIG="${2:-}"; shift 2 ;;
    -c|--container)   CONTAINER="${2:-}"; shift 2 ;;
    --exec)           EXEC_KIND="${2:-}"; shift 2 ;;
    -p|--new-password) NEWPASS="${2:-}"; shift 2 ;;
    -y|--yes)         ASSUME_YES=1; shift ;;
    -h|--help)        usage ;;
    *) die_l "Unknown parameters: $1 (-h to view usage)" "Unknown option: $1 (-h for usage)" ;;
  esac
done

# ---- Read database.* from config.json (only in local mode and when no connection is given explicitly) -----
# Priority is given to using python3 for parsing (robust); when python3 is missing, grep is returned (config.json has regular fields).
read_config_json() {
  local path="$1"
  [[ -f "$path" ]] || return 1
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$path" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1])).get("database", {})
except Exception:
    sys.exit(1)
# Supports giving dsn directly or by fields
if d.get("dsn"):
    print("DSN\t" + d["dsn"]); sys.exit(0)
for k in ("host","port","user","password","dbname","sslmode"):
    if d.get(k) is not None:
        print(k.upper() + "\t" + str(d[k]))
PY
  else
    # Minimalist fallback: key-by-key grep (values are strings or numbers)
    local k
    for k in host port user password dbname sslmode; do
      local v
      v=$(grep -oE "\"$k\"[[:space:]]*:[[:space:]]*(\"[^\"]*\"|[0-9]+)" "$path" 2>/dev/null \
            | head -1 | sed -E "s/.*:[[:space:]]*//; s/^\"//; s/\"$//") || true
      [[ -n "$v" ]] && echo -e "${k^^}\t$v"
    done
  fi
}

apply_config_fields() {
  local line key val
  while IFS=$'\t' read -r key val; do
    [[ -z "$key" ]] && continue
    case "$key" in
      DSN)      [[ -z "$DSN" ]] && DSN="$val" ;;
      HOST)     [[ -z "$HOST" ]] && HOST="$val" ;;
      PORT)     [[ -z "$PORT" ]] && PORT="$val" ;;
      USER)     [[ -z "$USER" ]] && USER="$val" ;;
      PASSWORD) [[ -z "$DBPASS" ]] && DBPASS="$val" ;;
      DBNAME)   [[ -z "$DBNAME" ]] && DBNAME="$val" ;;
      SSLMODE)  [[ -z "$SSLMODE" ]] && SSLMODE="$val" ;;
    esac
  done
}

# ----Auto judgment mode---------------------------------------------------------
if [[ -z "$MODE" ]]; then
  if [[ -n "$DSN$HOST$USER$DBNAME" || -n "${ARTEX_PG_DSN:-}" || -f "${CONFIG:-config.json}" ]]; then
    MODE="local"
  elif command -v docker >/dev/null 2>&1 && [[ -f docker-compose.yml ]]; then
    MODE="docker"
  else
    MODE="local"
  fi
fi
info_l "Deployment mode: $MODE" "Deployment mode: $MODE"

# ----Collect new passwords-----------------------------------------------------------------
if [[ -z "$NEWPASS" ]]; then
 read -r -s -p "$(msg 'Enter new password (username is ARTEX): ' 'Enter new password (username is ARTEX): ')" NEWPASS; echo >&2
  [[ -n "$NEWPASS" ]] || die_l "Password cannot be empty" "Password cannot be empty"
 read -r -s -p "$(msg 'Confirm new password: ' 'Confirm new password: ')" NEWPASS2; echo >&2
  [[ "$NEWPASS" == "$NEWPASS2" ]] || die_l "Two inputs are inconsistent" "Passwords do not match"
fi
[[ -n "$NEWPASS" ]] || die_l "Password cannot be empty" "Password cannot be empty"

# Pass the password to psql through environment variables (\getenv reads, does not enter argv/ps)
export ARTEX_RESET_NEWPASS="$NEWPASS"

# bcrypt is generated in the library and upsert; the password is automatically escaped with :'newpw'. CREATE EXTENSION idempotent,
# If the database role does not have extended permissions, an error will be reported here (for prompts, see the failed branch of run below).
SQL=$(cat <<SQL
\\set ON_ERROR_STOP on
\\getenv newpw ARTEX_RESET_NEWPASS
CREATE EXTENSION IF NOT EXISTS pgcrypto;
INSERT INTO settings(key, value)
VALUES ('$PASS_KEY', crypt(:'newpw', gen_salt('bf', $BCRYPT_COST)))
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();
SQL
)

# ----Execution-----------------------------------------------------------------
if [[ "$MODE" == "local" ]]; then
  # Connection information priority: command line > --dsn/$ARTEX_PG_DSN > config.json
  if [[ -z "$DSN" && -z "$HOST$USER$DBNAME" ]]; then
    [[ -n "${ARTEX_PG_DSN:-}" ]] && DSN="$ARTEX_PG_DSN"
  fi
  if [[ -z "$DSN" && -z "$HOST$USER$DBNAME" ]]; then
    cfg="${CONFIG:-config.json}"
    if [[ -f "$cfg" ]]; then
      info_l "Read database configuration from $cfg" "Reading database config from $cfg"
      apply_config_fields < <(read_config_json "$cfg")
    fi
  fi

  command -v psql >/dev/null 2>&1 || die_l "psql not found on this machine (please install postgresql-client, or use -m docker instead)" "psql not found locally (install postgresql-client or use -m docker)"

  declare -a PSQL_ARGS=()
  if [[ -n "$DSN" ]]; then
    PSQL_ARGS=("$DSN")
    target="$DSN"
  else
    [[ -n "$USER"   ]] || die_l "Missing database user (-U) or valid config.json/DSN" "Missing database user (-U) or valid config.json/DSN"
    [[ -n "$DBNAME" ]] || die_l "Missing database name (-d) or valid config.json/DSN" "Missing database name (-d) or valid config.json/DSN"
    HOST="${HOST:-127.0.0.1}"; PORT="${PORT:-5432}"; SSLMODE="${SSLMODE:-disable}"
    PSQL_ARGS=(-h "$HOST" -p "$PORT" -U "$USER" -d "$DBNAME")
    [[ -n "$SSLMODE" ]] && export PGSSLMODE="$SSLMODE"
    [[ -n "$DBPASS" ]] && export PGPASSWORD="$DBPASS"
    target="$USER@$HOST:$PORT/$DBNAME"
  fi

  info_l "Target database: $target" "Target database: $target"
  if [[ "$ASSUME_YES" -ne 1 ]]; then
 read -r -p "$(msg 'Reset ARTEX password in this database? [y/N] ' 'Reset ARTEX password in this database? [y/N] ')" ans
    [[ "$ans" == "y" || "$ans" == "Y" ]] || die_l "Canceled" "Cancelled"
  fi

  if ! printf '%s\n' "$SQL" | psql "${PSQL_ARGS[@]}" -v ON_ERROR_STOP=1 -q >/dev/null; then
    die_l "Write failed. If pgcrypto permission/missing is reported, please use a role with the permission to create extensions, or manually execute CREATE EXTENSION pgcrypto first." \
          "Write failed. If pgcrypto is missing or permission was denied, use a role with CREATE EXTENSION privileges or run CREATE EXTENSION pgcrypto first."
  fi

else
  # ---- docker ----
  command -v docker >/dev/null 2>&1 || die_l "docker not found" "docker not found"
  CONTAINER="${CONTAINER:-postgres}"

  # Select the exec method: give priority to docker compose exec (service name), otherwise docker exec (container name)
  if [[ -z "$EXEC_KIND" ]]; then
    if docker compose version >/dev/null 2>&1 && [[ -f docker-compose.yml ]]; then
      EXEC_KIND="compose"
    else
      EXEC_KIND="docker"
    fi
  fi

  # psql credentials in the container: command line first, followed by POSTGRES_* of .env, then return to compose default (artex)
  if [[ -f .env ]]; then
    # shellcheck disable=SC1091
    set -a; . ./.env; set +a
  fi
  DUSER="${USER:-${POSTGRES_USER:-artex}}"
  DNAME="${DBNAME:-${POSTGRES_DB:-artex}}"
  [[ -n "$DBPASS" ]] && export PGPASSWORD="$DBPASS"
  [[ -z "${PGPASSWORD:-}" && -n "${POSTGRES_PASSWORD:-}" ]] && export PGPASSWORD="$POSTGRES_PASSWORD"

  info_l "Target: psql -U $DUSER -d $DNAME in container $CONTAINER (exec=$EXEC_KIND)" "Target: psql -U $DUSER -d $DNAME inside container $CONTAINER (exec=$EXEC_KIND)"
  if [[ "$ASSUME_YES" -ne 1 ]]; then
 read -r -p "$(msg 'Reset ARTEX password in this container database? [y/N] ' 'Reset ARTEX password in this container database? [y/N] ')" ans
    [[ "$ans" == "y" || "$ans" == "Y" ]] || die_l "Canceled" "Cancelled"
  fi

  # -e only takes the name without the value → inherited from the current environment, the password does not appear in the docker command argv.
  declare -a EXEC_CMD
  if [[ "$EXEC_KIND" == "compose" ]]; then
    EXEC_CMD=(docker compose exec -T -e ARTEX_RESET_NEWPASS -e PGPASSWORD "$CONTAINER"
              psql -U "$DUSER" -d "$DNAME" -v ON_ERROR_STOP=1 -q)
  else
    EXEC_CMD=(docker exec -i -e ARTEX_RESET_NEWPASS -e PGPASSWORD "$CONTAINER"
              psql -U "$DUSER" -d "$DNAME" -v ON_ERROR_STOP=1 -q)
  fi

  if ! printf '%s\n' "$SQL" | "${EXEC_CMD[@]}" >/dev/null; then
    die_l "Write failed. Please confirm that the container name (-c), database account (POTGRES_* of .env), and role have pgcrypto permissions." \
          "Write failed. Verify the container name (-c), database credentials (.env POSTGRES_*), and pgcrypto extension privileges."
  fi
fi

unset ARTEX_RESET_NEWPASS
echo "$(msg '✓ ARTEX admin password reset. Log in with username ARTEX and the new password (no restart needed).' '✓ ARTEX admin password reset. Log in with username ARTEX and the new password (no restart needed).')"
