#!/bin/sh
# Measures the processor and memory that Cloud Sync uses on an MPC during one stage of TESTPLAN.md's section H, and
# compares them with that stage's limits:
#
#   sh usage.sh STAGE [SECONDS]      for example: sh usage.sh idle 60
#   sh usage.sh list                 the stages and their limits
#
# Start the stage first, and then this. It only reads /proc, so it changes nothing and can't slow the MPC down.
#
# Processor use is in percent of one core. A first-generation MPC has four, and keeps two of them for sound and MIDI
# (isolcpus), so Cloud Sync shares the other two with MPC's screens. Memory is what the program holds in RAM (VmRSS). The service, its low-priority program (which it starts for transfers and checksums, and ends again) and the
# screens' program are added up, because all of them are Cloud Sync.
# MPC's own use is shown to compare with, and has no limit.
#
# Uploading and downloading use more of the processor the faster the internet connection is, so their limit is for each
# MB/s that the MPC sent or received meanwhile.

# stage, most processor use on average (%), of (all, or each MB/s sent or received), most memory (MB), what happens
LIMITS="idle 2 all 64 Up to date, screens closed
screens 30 all 128 Home screen open
write 30 all 64 A program writes a 500 MB file to a Cloud Sync Folder
checksum 60 all 64 Cloud Sync reads a 500 MB file before its upload
upload 40 sent 64 A 500 MB file uploads
download 40 received 64 A 500 MB file downloads
add 60 all 64 A folder with thousands of files is added"

if [ "${1:-}" = list ] || [ -z "${1:-}" ]; then
    echo "$LIMITS" | while read -r s c of m what; do
        [ $of = all ] && of= || of=" for each MB/s $of"
        echo "$s: at most $c% of one core$of, and $m MB. $what."
    done
    [ -n "${1:-}" ]
    exit
fi
STAGE=$1
SECONDS_=${2:-30}
set -- $(echo "$LIMITS" | grep "^$STAGE ")
[ -n "${4:-}" ] || { echo "There's no stage named $STAGE. The stages are:"; sh "$0" list; exit 2; }
MAXCPU=$2 OF=$3 MAXMEM=$4

# USAGE_PIDS: for this script's own test. On an MPC, Linux adds up the service with all that it starts.
SERVICE=/sys/fs/cgroup/system.slice/mpccloudsync.service
service() { [ -n "${USAGE_PIDS:-}" ] || systemctl show -p MainPID --value mpccloudsync | grep -v '^0$'; }
screens() { echo "${USAGE_PIDS:-$(pidof mpccloudsync-screen)}"; }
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
all() { # processor time of Cloud Sync, the same way
    [ -n "${USAGE_PIDS:-}" ] && u=0 || u=$(sed -n 's/^usage_usec \([0-9]*\)[0-9]\{4\}$/\1/p' $SERVICE/cpu.stat)
    echo $((${u:-0} + $(ticks "$(screens)")))
}
memory() {
    m=0
    for p in $(screens) $([ -n "${USAGE_PIDS:-}" ] || cat $SERVICE/cgroup.procs); do m=$((m + $(sed -n 's/^VmRSS:[^0-9]*\([0-9]*\).*/\1/p' "/proc/$p/status" 2>/dev/null || echo 0) + 0)); done
    echo $m
}
# KB received and sent so far, on every network connection
network() { sed -n '/^ *lo:/d; s/^[^:]*: *//p' /proc/net/dev | { r=0 s=0; while read -r a b c d e f g h i _; do r=$((r + a / 1024)) s=$((s + i / 1024)); done; echo "$r $s"; }; }
now() { cut -d' ' -f1 /proc/uptime | tr -d .; }  # 1/100 s, the same unit

P="$(service) $(screens)"
[ -n "${P# }" ] || { echo "Cloud Sync isn't running."; exit 2; }
net=$(network)
start=$(now) first=$(all) mfirst=$(ticks "$(mpc)")
t=$start c=$first peak=0 mem=0 i=0
while [ $i -lt "$SECONDS_" ]; do
    sleep 1
    [ "$(screens)" = "${P#* }" ] || { echo "Cloud Sync's screens were opened or closed meanwhile. Measure again."; exit 2; }
    t2=$(now) c2=$(all) r=$(memory)
    [ "$t2" -le "$t" ] || { u=$(((c2 - c) * 100 / (t2 - t))); [ $u -le $peak ] || peak=$u; }
    [ "$r" -le $mem ] || mem=$r
    t=$t2 c=$c2 i=$((i + 1))
done
[ "$(service) $(screens)" = "$P" ] || { echo "Cloud Sync started again meanwhile. Measure again."; exit 2; }
tenths=$(((c - first) * 1000 / (t - start)))
mb=$(((mem + 1023) / 1024))
set -- $net $(network)
received=$((($3 - $1) * 100 / (t - start))) sent=$((($4 - $2) * 100 / (t - start)))  # KB/s
max=$((MAXCPU * 10)) limit="limit $MAXCPU%"
if [ "$OF" != all ]; then
    [ "$OF" = sent ] && rate=$sent || rate=$received
    [ "$rate" -ge 256 ] || { echo "The MPC $OF only $rate KB/s, so nothing is ${STAGE}ing. Start the $STAGE first."; exit 2; }
    max=$((MAXCPU * 10 * rate / 1024)) limit="limit $((max / 10))%, for $rate KB/s $OF"
fi
echo "$STAGE, $SECONDS_ s: $((tenths / 10)).$((tenths % 10))% of one core on average ($limit), $peak% at most in a second"
echo "  memory: $mb MB at most (limit $MAXMEM MB)"
[ -n "${USAGE_PIDS:-}" ] || echo "  MPC meanwhile: $((($(ticks "$(mpc)") - mfirst) * 100 / (t - start)))% of one core; sent $sent and received $received KB/s"
if [ $tenths -le $max ] && [ $mb -le "$MAXMEM" ]; then echo "  Passed"; else echo "  Failed"; exit 1; fi
