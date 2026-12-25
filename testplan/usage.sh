#!/bin/sh
# Measures the processor and memory that Cloud Sync uses on an MPC during one stage of TESTPLAN.md's section H, and
# compares them with that stage's limits:
#
#   sh usage.sh STAGE [SECONDS]      for example: sh usage.sh idle 60
#   sh usage.sh list                 the stages and their limits
#
# Start the stage first, and then this. It only reads /proc, so it changes nothing and can't slow the MPC down.
#
# Processor use is in percent of one core. A first-generation MPC has four, so 100% is a quarter of it. Memory is what
# the program holds in RAM (VmRSS). The service and the screens' program are added up, because both are Cloud Sync.
# MPC's own use is shown to compare with, and has no limit.

# stage, most processor use on average (%), most memory (MB), what happens in it
LIMITS="idle 2 48 Up to date, screens closed
screens 60 80 Home screen open
write 60 48 A program writes a 500 MB file to a Cloud Sync Folder
checksum 100 48 Cloud Sync reads a 500 MB file before its upload
upload 60 48 A 500 MB file uploads
download 60 48 A 500 MB file downloads
add 100 96 A folder with thousands of files is added"

if [ "${1:-}" = list ] || [ -z "${1:-}" ]; then
    echo "$LIMITS" | while read -r s c m what; do echo "$s: at most $c% and $m MB. $what."; done
    [ -n "${1:-}" ]
    exit
fi
STAGE=$1
SECONDS_=${2:-30}
set -- $(echo "$LIMITS" | grep "^$STAGE ")
[ -n "${3:-}" ] || { echo "There's no stage named $STAGE. The stages are:"; sh "$0" list; exit 2; }
MAXCPU=$2 MAXMEM=$3

pids() { echo "${USAGE_PIDS:-$(pidof mpccloudsyncd mpccloudsync-screen)}"; }  # USAGE_PIDS: for this script's own test
mpc() { [ -n "${USAGE_PIDS:-}" ] || pidof MPC; }
# a program's processor time so far, in 1/100 s. Its name, in brackets, can have spaces, so what's after it is counted.
ticks() {
    t=0
    for p in $1; do
        set -- $(sed 's/.*) //' "/proc/$p/stat" 2>/dev/null)
        t=$((t + ${12:-0} + ${13:-0}))
    done
    echo $t
}
memory() {
    m=0
    for p in $1; do m=$((m + $(sed -n 's/^VmRSS:[^0-9]*\([0-9]*\).*/\1/p' "/proc/$p/status" 2>/dev/null || echo 0) + 0)); done
    echo $m
}
now() { cut -d' ' -f1 /proc/uptime | tr -d .; }  # 1/100 s, the same unit

P=$(pids)
[ -n "$P" ] || { echo "Cloud Sync isn't running."; exit 2; }
start=$(now) first=$(ticks "$P") mfirst=$(ticks "$(mpc)")
t=$start c=$first peak=0 mem=0 i=0
while [ $i -lt "$SECONDS_" ]; do
    sleep 1
    [ "$(pids)" = "$P" ] || { echo "Cloud Sync started or stopped a program meanwhile. Measure again."; exit 2; }
    t2=$(now) c2=$(ticks "$P") r=$(memory "$P")
    [ "$t2" -le "$t" ] || { u=$(((c2 - c) * 100 / (t2 - t))); [ $u -le $peak ] || peak=$u; }
    [ "$r" -le $mem ] || mem=$r
    t=$t2 c=$c2 i=$((i + 1))
done
tenths=$(((c - first) * 1000 / (t - start)))
mb=$(((mem + 1023) / 1024))
echo "$STAGE, $SECONDS_ s: $((tenths / 10)).$((tenths % 10))% of one core on average (limit $MAXCPU%), $peak% at most in a second"
echo "  memory: $mb MB at most (limit $MAXMEM MB)"
[ -n "${USAGE_PIDS:-}" ] || echo "  MPC meanwhile: $((($(ticks "$(mpc)") - mfirst) * 100 / (t - start)))% of one core"
if [ $tenths -le $((MAXCPU * 10)) ] && [ $mb -le "$MAXMEM" ]; then echo "  Passed"; else echo "  Failed"; exit 1; fi
