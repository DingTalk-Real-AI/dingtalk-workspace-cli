#!/bin/sh
set -eu

# Arguments: package, exact serial pattern, expected serial count, shard label.
# Capture before piping so a failed go test cannot produce a partial plan.
listing=$(go test "$1" -list '^(Test|Example|Fuzz)')
printf '%s\n' "$listing" | awk -v pattern="$2" -v count="$3" -v shard="$4" '
	BEGIN {
		n = split(substr(pattern, 3, length(pattern)-4), names, /[|]/)
		for (i = 1; i <= n; i++) {
			if (names[i] !~ /^Test[[:alnum:]_]+$/ || expected[names[i]]++)
				bad = 1
		}
	}
	/^(Test|Example|Fuzz)/ {
		if (seen[$0]++) { print "duplicate top-level name:", $0; bad = 1 }
		if ($0 ~ pattern) serial++; else race++
	}
	END {
		for (name in expected) if (!(name in seen)) {
			print "missing serial test:", name; bad = 1
		}
		if (bad || n != count || serial != n || !race) exit 1
		printf "%s partitions cover %d top-level tests exactly once (schema-serial=%d race=%d)\n", shard, serial+race, serial, race
	}'
