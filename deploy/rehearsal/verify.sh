#!/bin/sh
# Optional full gate. The repository verify target requires a separate
# gateway_ledger_test. Never reuse a caller's PostgreSQL instance.
exec env -i PATH="$PATH" HOME="$HOME" GOWORK=off GOENV=off GOTOOLCHAIN=local \
    GOPROXY=off GOFLAGS='-p=2 -mod=readonly' sh -eu <<'VERIFY'
umask 077
root=$(mktemp -d /tmp/g17.verify.XXXXXXXX)
export PGHOST="$root" PGPORT=5618 PGUSER=gw_verify
echo "Private verify log: $root/verify.log"
initdb -D "$root/data" -U "$PGUSER" -A trust --auth-host=reject --no-locale -E UTF8 >"$root/init.log"
stop() {
    if [ -f "$root/data/postmaster.pid" ]; then
        pg_ctl -D "$root/data" -m fast -w -t 20 stop || exit 1
    fi
    rm -rf "$root/data"
}
trap stop EXIT
pg_ctl -D "$root/data" -l "$root/pg.log" -w -t 20 \
    -o "-k $root -p $PGPORT -c listen_addresses='' -c statement_timeout=15000 -c idle_in_transaction_session_timeout=15000" start
createdb --maintenance-db=postgres gateway_ledger_test
export TEST_DATABASE_URL="host=$root port=$PGPORT dbname=gateway_ledger_test user=$PGUSER sslmode=disable"
make verify >"$root/verify.log" 2>&1 && make rehearse-local
VERIFY
