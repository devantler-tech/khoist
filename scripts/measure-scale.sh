#!/bin/sh
# Run from a Linux checkout. SQL uses a temporary PostgreSQL 15+ on loopback.
# Each controller run includes one minute of API refusal. Collect only reads logs.
set -eu
umask 077
export GOMAXPROCS="${GOMAXPROCS:-4}"

machine() {
	uname -smr
	awk -F ': ' '/^model name/ {print $2; exit}' /proc/cpuinfo
	printf 'Available processors %s, GOMAXPROCS %s\n' "$(nproc)" "$GOMAXPROCS"
	awk '/^MemTotal/ {print}' /proc/meminfo
	for file in /sys/fs/cgroup/cpu.max /sys/fs/cgroup/memory.max; do
		if [ -r "$file" ]; then printf '%s %s\n' "$file" "$(cat "$file")"; fi
	done
	go version
	if command -v pg_ctl >/dev/null; then pg_ctl --version; fi
}

if [ "$#" -eq 1 ] && [ "$1" = machine ]; then
	machine
	exit 0
fi

usage() {
	printf '%s\n' 'measure-scale.sh machine' 'measure-scale.sh {all|controller|sql} NEW_DIR' \
		'measure-scale.sh collect {all|controller|sql} NEW_DIR LOG_DIR' >&2
	exit 2
}

logs=
if [ "${1-}" = collect ]; then
	[ "$#" -eq 4 ] || usage
	logs=$(cd "$4" && pwd)
	shift
elif [ "$#" -ne 2 ]; then
	usage
fi
out=$2
case "$1" in
all) set -- controller sql ;;
controller | sql) set -- "$1" ;;
*) usage ;;
esac
mkdir -- "$out"
out=$(cd "$out" && pwd)
cd "$(dirname "$0")/.."
if [ -z "$logs" ]; then machine >"$out/machine.txt"; fi

run_trial() (
	n=$1
	log="$out/$prefix-$n-$run.log"
	printf '%s products=%s run=%s\n' "$mode" "$n" "$run" >&2
	cd "internal/$pkg" || exit 1
	if [ "$mode" = controller ]; then
		KHOIST_SCALE_COUNT=$n KHOIST_SCALE_RUN=$run "$bin" \
			-test.run '^TestProductScale$' -test.v -test.timeout=5m
	else
		KHOIST_TEST_POSTGRES=1 "$bin" \
			-test.run "^TestSQLScale$/^$n\$" -test.v -test.timeout=2m
	fi >"$log" 2>&1 || {
		echo "Test failed. See $log" >&2
		exit 1
	}
)

for mode; do
	if [ "$mode" = controller ]; then
		pkg=controller
		prefix=controller
		fields='products run phase elapsed_us settled_us cpu_us peak_rss_kib get list watch put rejected unchanged cached_get cached_list rows ready total'
	else
		pkg=sqlproduct
		prefix=workloads
		fields='products repeat consumer_gets pg_sessions pg_scans wall_us get_p50_us get_p95_us go_cpu_us go_peak_rss_kib'
	fi
	bin="$out/$mode.test"
	if [ -z "$logs" ]; then
		go test -c -buildvcs=false -tags=scale -o "$bin" "./internal/$pkg"
	fi
	printf '%s\n' "$fields" | tr ' ' '\t' >"$out/$mode.partial"
	for run in 1 2 3; do
		# Stagger controller starts by 2s and 12s. Only these runs overlap.
		# The SQL fixtures use the same local port, one at a time.
		if [ -z "$logs" ] && [ "$mode" = controller ]; then
			run_trial 10 &
			small=$!
			sleep 2
			run_trial 100 &
			medium=$!
			sleep 12
			run_trial 1000 &
			large=$!
			failed=0
			for pid in "$small" "$medium" "$large"; do
				wait "$pid" || failed=1
			done
			[ "$failed" = 0 ] || exit 1
		fi
		for n in 10 100 1000; do
			log="${logs:-$out}/$prefix-$n-$run.log"
			if [ -z "$logs" ] && [ "$mode" = sql ]; then run_trial "$n"; fi
			# Reject missing, duplicated, failed or mismatched samples.
			awk -v mode="$mode" -v n="$n" -v run="$run" '
				BEGIN {
					FS=OFS="\t"
					split("cold change restart shared_down shared_up failing outage delete", phases, " ")
				}
				/^PASS$/ { passed++ }
				/^FAIL/ { bad=1 }
				mode=="controller" && $1 ~ /(^| )SCALE$/ {
					if (NF!=19 || $2!=n || $3!=run) bad=1
					for (i=2; i<=NF; i++) if (i!=4 && $i !~ /^-?[0-9]+$/) bad=1
					seen[$4]++
					sub(/^[^\t]*\t/, "")
					print
					rows++
				}
				mode=="sql" && $1 ~ /(^| )SQL_SCALE$/ {
					if (NF!=10 || $2!=n || $3!=n/10 || $4!=$3 || $5!=$3) bad=1
					for (i=2; i<=NF; i++) if ($i !~ /^[0-9]+$/) bad=1
					print $2,run,$3,$4,$5,$6,$7,$8,$9,$10
					rows++
				}
				END {
					if (mode=="controller") for (i in phases) if (seen[phases[i]]!=1) bad=1
					if (bad || passed!=1 || rows!=(mode=="sql" ? 1 : 8)) exit 1
				}' "$log" >>"$out/$mode.partial" || {
				echo "Invalid sample in $log" >&2
				exit 1
			}
		done
	done
	if [ -z "$logs" ]; then rm -f "$bin"; fi
	mv "$out/$mode.partial" "$out/$mode.tsv"
	printf '%s\n' "$out/$mode.tsv"
done
