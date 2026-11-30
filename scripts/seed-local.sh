#!/usr/bin/env bash

# Never trace database credentials, including when invoked with bash -x.
set +x
set -Eeuo pipefail
trap 'unset DB_PASSWORD PGPASSWORD' EXIT

CURRENT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
DATABASE_DIR="${CURRENT_DIR}/../components/database"
DB_HOST="${DB_HOST:-localhost}"
DB_PORT="${DB_PORT:-5432}"
DB_USER="${DB_USER:-postgres}"
DB_NAME="${DB_NAME:-postgres}"
DB_SSL="${DB_SSL:-disable}"
CONFIRMED=false

usage() {
    cat <<'HELP'
Usage: ./scripts/seed-local.sh [options]

Apply migrations and load development showcase data into an existing local DB.
Defaults: localhost:5432, user postgres, database postgres.
DB_HOST, DB_PORT, DB_USER, DB_NAME and DB_SSL can override these defaults.
The database must already exist. Only loopback hosts are accepted.

  --host HOST       localhost or 127.0.0.1
  --port PORT       PostgreSQL port (including a local port-forward)
  --user USER       Database user
  --database NAME   Database name
  --yes, -y         Explicitly confirm this is a development database
  --help, -h        Show this help

The password is prompted without echo, or supplied through DB_PASSWORD.
Non-interactive use requires DB_PASSWORD and --yes (or confirmation on stdin).
Never pass a password as a command-line argument or target production.
HELP
}

require_value() {
    if [[ -z "${2:-}" || "${2:-}" == --* ]]; then
        echo "Missing value for ${1}" >&2
        exit 1
    fi
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --host) require_value "$1" "${2:-}"; DB_HOST="$2"; shift 2 ;;
        --port) require_value "$1" "${2:-}"; DB_PORT="$2"; shift 2 ;;
        --user) require_value "$1" "${2:-}"; DB_USER="$2"; shift 2 ;;
        --database) require_value "$1" "${2:-}"; DB_NAME="$2"; shift 2 ;;
        --yes|-y) CONFIRMED=true; shift ;;
        --help|-h) usage; exit 0 ;;
        *) echo "Unsupported argument; use --help. Passwords belong in the prompt or DB_PASSWORD." >&2; exit 1 ;;
    esac
done

case "${APP_PRODUCTION:-false}" in
    false) ;;
    true) echo "Refusing to load demo seeds with APP_PRODUCTION=true" >&2; exit 1 ;;
    *) echo "APP_PRODUCTION must be false for local demo seeding" >&2; exit 1 ;;
esac
case "${DB_HOST}" in
    localhost|127.0.0.1) ;;
    *) echo "Local seeding accepts loopback hosts only. Use a local port-forward for a development cluster." >&2; exit 1 ;;
esac
if [[ ! "${DB_PORT}" =~ ^[0-9]{1,5}$ ]] || (( 10#${DB_PORT} < 1 || 10#${DB_PORT} > 65535 )); then
    echo "DB_PORT must be between 1 and 65535" >&2
    exit 1
fi
case "${DB_SSL}" in
    disable|require|verify-ca|verify-full) ;;
    *) echo "Invalid DB_SSL mode" >&2; exit 1 ;;
esac

for tool in migrate psql pg_isready jq; do
    if ! command -v "${tool}" > /dev/null 2>&1; then
        echo "Required tool missing: ${tool}. Install PostgreSQL client tools, jq and golang-migrate." >&2
        exit 1
    fi
done

printf 'Development seed target: host=%s port=%s user=%s database=%s ssl=%s\n' \
    "${DB_HOST}" "${DB_PORT}" "${DB_USER}" "${DB_NAME}" "${DB_SSL}"
echo "This applies migrations and adds public demo accounts/data. Never use a production database."
if [[ "${CONFIRMED}" != true ]]; then
    if ! IFS= read -r -p "Type yes to confirm this development database: " answer || [[ "${answer}" != yes ]]; then
        echo "Seeding cancelled; no database commands were run." >&2
        exit 1
    fi
fi

if [[ -z "${DB_PASSWORD:-}" ]]; then
    if [[ ! -t 0 ]]; then
        echo "DB_PASSWORD is required for non-interactive seeding" >&2
        exit 1
    fi
    if ! IFS= read -r -s -p "Development database password: " DB_PASSWORD; then
        printf '\nSeeding cancelled.\n' >&2
        exit 1
    fi
    printf '\n'
fi
if [[ -z "${DB_PASSWORD}" ]]; then
    echo "Database password cannot be empty" >&2
    exit 1
fi

# Always use this checkout's migrations/seed, independent of the caller's CWD.
export DB_HOST DB_PORT DB_USER DB_NAME DB_SSL DB_PASSWORD
export APP_PRODUCTION=false RUN_SEEDS=true
export MIGRATIONS_DIR="${DATABASE_DIR}/migrations" SEED_FILE="${DATABASE_DIR}/seeds/seed.sql"
bash "${DATABASE_DIR}/migrate.sh"
echo "Development showcase loaded. Fresh demo accounts use password pass; existing passwords are unchanged."
