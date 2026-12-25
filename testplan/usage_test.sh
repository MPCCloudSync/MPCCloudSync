#!/bin/sh
# Tests usage.sh itself, on Linux: that it tells an idle program from a busy one, and adds up two programs.
# The programs it measures here are a sleep and an empty loop, not Cloud Sync.
cd "$(dirname "$0")" || exit 1
bad=0
check() { # check NAME WANTED-EXIT-CODE STAGE PIDS
    out=$(USAGE_PIDS=$4 sh ./usage.sh "$3" 3 2>&1)
    code=$?
    if [ $code = "$2" ]; then echo "ok   $1"; else echo "FAIL $1: exit $code, not $2"; bad=1; fi
    echo "$out" | sed 's/^/       /'
}
sleep 60 & quiet=$!
sh -c 'while :; do :; done' & busy=$!
trap 'kill $quiet $busy 2>/dev/null' EXIT
check "a quiet program passes as idle" 0 idle $quiet
check "a busy program fails as idle" 1 idle $busy
check "a busy one with a quiet one fails too" 1 idle "$quiet $busy"
check "an unknown stage is refused" 2 nothing $quiet
check "uploading is refused when nothing is sent" 2 upload $quiet
sh ./usage.sh list | grep -q '^upload: at most' && echo "ok   the stages are listed" || { echo "FAIL the list"; bad=1; }
exit $bad
