#!/bin/bash

set -e

# Directory of this script, so default paths resolve whether run locally
# (files live next to this script) or in the container (where the Dockerfile
# copies them to /migrations and /seeds).
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"

# Variables (replace these with actual values or pass them via environment variables)
DB_HOST=${DB_HOST:-"localhost"}
DB_PORT=${DB_PORT:-5432}
DB_USER=${DB_USER:-"postgres"}
: "${DB_PASSWORD:?DB_PASSWORD must be supplied from a Kubernetes secret or environment}"
DB_NAME=${DB_NAME:-"postgres"}
MIGRATIONS_DIR=${MIGRATIONS_DIR:-"$SCRIPT_DIR/migrations"}
SEED_FILE=${SEED_FILE:-"$SCRIPT_DIR/seeds/seed.sql"}

DB_SSL=${DB_SSL:-disable}
case "$DB_SSL" in disable|require|verify-ca|verify-full) ;; *) echo "Invalid DB_SSL mode" >&2; exit 1 ;; esac
RUN_SEEDS=${RUN_SEEDS:-false}
case "$RUN_SEEDS" in true|false) ;; *) echo "RUN_SEEDS must be true or false" >&2; exit 1 ;; esac
if [[ "${APP_PRODUCTION:-false}" == true ]]; then
  if [[ "$RUN_SEEDS" == true || "$DB_SSL" == disable || "$DB_PASSWORD" == password || "$DB_PASSWORD" == postgres ]]; then
    echo "Production migrations require database TLS, non-default credentials and disabled demo seeds" >&2
    exit 1
  fi
fi
# URL-encode secret values. Never print the connection URL or credentials.
uri_encode() { jq -rn --arg value "$1" '$value|@uri'; }
DB_URL="postgres://$(uri_encode "$DB_USER"):$(uri_encode "$DB_PASSWORD")@$DB_HOST:$DB_PORT/$(uri_encode "$DB_NAME")?sslmode=$DB_SSL"
if [[ -n "${DB_SSL_ROOT_CERT:-}" ]]; then
  DB_URL+="&sslrootcert=$(uri_encode "$DB_SSL_ROOT_CERT")"
  export PGSSLROOTCERT="$DB_SSL_ROOT_CERT"
fi
export PGHOST="$DB_HOST" PGPORT="$DB_PORT" PGUSER="$DB_USER" PGPASSWORD="$DB_PASSWORD" PGDATABASE="$DB_NAME" PGSSLMODE="$DB_SSL"

function wait_for_db() {
  counter=0
  while ! pg_isready -h "$DB_HOST" -p "$DB_PORT"; do
    echo "Waiting for PostgreSQL to be ready on $DB_HOST:$DB_PORT"
    sleep 5
    counter=$((counter+1))
    if [ $counter -ge 24 ]; then  # 24 * 5 seconds = 2 minutes
      echo "Database connection timed out after 2 minutes."
      exit 1
    fi
  done
}

# Wait for the DB to be ready
wait_for_db

# Run migrations using golang-migrate
echo "Running database migrations..."
migrate -database "$DB_URL" -path "$MIGRATIONS_DIR" up || { echo "Migration failed"; exit 1; }
echo "Migrations completed."

# Demo seed users are an explicit development-only opt-in.
if [[ "$RUN_SEEDS" == true ]]; then
  echo "Seeding the database with initial data..."
  PGOPTIONS="${PGOPTIONS:+$PGOPTIONS }-c iot.allow_demo_seed=on -c iot.production=off" \
    psql -X -v ON_ERROR_STOP=1 -f "$SEED_FILE" || { echo "Seeding failed"; exit 1; }
  echo "Seeding completed."
else
  echo "Demo seeding disabled."
fi

set +e

echo "Exiting with 0 code"
exit 0
