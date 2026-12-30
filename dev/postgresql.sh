#!/usr/bin/env bash
# A PostgreSQL in Docker for the Go tests, with a password and TLS alone. Without it
# the tests run on SQLite only. Needs Docker and openssl.
#
#   eval "$(dev/postgresql.sh start)"   starts it and sets what the tests read
#   dev/postgresql.sh stop              removes it
#
# POSTGRESQL_VERSION  the image tag, 18-alpine by default
# POSTGRESQL_NAME     the container, varco-test-postgresql by default
# POSTGRESQL_PORT     the port on 127.0.0.1, 55432 by default
set -euo pipefail

NAME=${POSTGRESQL_NAME:-varco-test-postgresql}
PORT=${POSTGRESQL_PORT:-55432}
FILES=$(cd "$(dirname "$0")/.." && pwd)/.local/$NAME

case ${1:-} in
start)
  mkdir -p "$FILES"
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -pkeyopt ec_param_enc:named_curve -nodes -days 2 \
    -subj /CN=postgresql -addext 'subjectAltName=IP:127.0.0.1' -keyout "$FILES/tls.key" -out "$FILES/ca.crt" 2>/dev/null
  (umask 077 && openssl rand -hex 16 | tr -d '\n' >"$FILES/password")
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  # Nothing is kept, and nothing is waited for: it is for the tests alone.
  docker run -d --name "$NAME" -p "127.0.0.1:$PORT:5432" --tmpfs /var/lib/postgresql \
    -e PGDATA=/var/lib/postgresql/data -e POSTGRES_USER=varco -e POSTGRES_DB=varco -e POSTGRES_PASSWORD="$(cat "$FILES/password")" \
    -e CERTIFICATE="$(cat "$FILES/ca.crt")" -e KEY="$(cat "$FILES/tls.key")" \
    --entrypoint sh "postgres:${POSTGRESQL_VERSION:-18-alpine}" -c '
      umask 077; mkdir /tls; echo "$CERTIFICATE" >/tls/crt; echo "$KEY" >/tls/key; chown -R postgres /tls
      unset CERTIFICATE KEY
      exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/tls/crt -c ssl_key_file=/tls/key \
        -c fsync=off -c max_connections=300' >/dev/null
  for _ in $(seq 60); do
    # Over TCP: the server that prepares the database has only the socket.
    if docker exec "$NAME" pg_isready -q -h 127.0.0.1 -U varco 2>/dev/null; then ready=1 && break; fi
    sleep 0.5
  done
  [[ ${ready:-} == 1 ]] || { docker logs "$NAME" >&2; exit 1; }
  echo "export VARCO_TEST_POSTGRESQL=127.0.0.1:$PORT"
  echo "export VARCO_TEST_POSTGRESQL_FILES='$FILES'"
  ;;
stop)
  docker rm -f "$NAME" >/dev/null
  ;;
*)
  echo "usage: $0 start|stop" >&2
  exit 2
  ;;
esac
