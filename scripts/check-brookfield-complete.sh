#!/bin/sh
# Exit non-zero, naming each finding on a line of its own, when Brookfield First's
# lists look incomplete or wrongly made. It is the daily check beside
# scripts/check-brookfield-stale.sh (which only asks whether a refresh ran).
#
#   scripts/check-brookfield-complete.sh
#
# Findings (each a line "check-brookfield-complete: FOUND ..." on stderr):
#   - a Sunday since the last checked date has no row dated that day in
#     sources/brookfield-first/rows.jsonl (a Sunday sermon dated the Monday
#     shows up as a missing Sunday). Today's Sunday is not yet due, and a date
#     in $STATE/brookfield-complete-ignore (one YYYY-MM-DD a line, # comments)
#     is a Sunday with no service;
#   - a Morning RePhil number (data/morning-rephil.jsonl) is skipped, or two
#     different videos carry it (a Subsplash-only line beside the YouTube line
#     of the same number is one episode);
#   - an episode was numbered by count and not by title: its title does not
#     print "#<its number>";
#   - the numbers do not rise with the dates (number N dated before N-1);
#   - a list shrank since the last run: rows.jsonl of brookfield-first or
#     allennolan, or the lines of morning-rephil.jsonl, are fewer than the most
#     the check has seen. The baseline is never lowered, so a shrink stays
#     reported every day until the list is back; to accept a smaller list on
#     purpose, delete $STATE/brookfield-complete-counts.
#
# $STATE is $SERMON_INDEX_HOME/.local/state/sermon-index. The date of the last
# Sunday checked clean is kept in $STATE/brookfield-complete-checked (without it
# the check looks back 14 days), so a gap is reported until it is filled.
# The Laptop's sermon-index-brookfield-complete.timer runs this daily at 19:00
# UTC, after the 18:00 refresh, and its OnFailure= mails the Mayor.
# COMPLETE_ROOT (the checkout) and COMPLETE_TODAY (YYYY-MM-DD) are for tests.
set -eu

ROOT=${COMPLETE_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}
H=${SERMON_INDEX_HOME:-$HOME}
STATE=$H/.local/state/sermon-index
CHECKED=$STATE/brookfield-complete-checked
COUNTS=$STATE/brookfield-complete-counts
IGNORE=$STATE/brookfield-complete-ignore
BF=$ROOT/sources/brookfield-first/rows.jsonl
AL=$ROOT/sources/allennolan/rows.jsonl
RP=$ROOT/data/morning-rephil.jsonl
TODAY=${COMPLETE_TODAY:-$(date -u +%F)}

BAD=0
FIRST=
found() { BAD=$((BAD + 1)); [ -n "$FIRST" ] || FIRST=$*; echo "check-brookfield-complete: FOUND $*" >&2; }
# The OnFailure= mail carries only the last 20 lines of the journal, and the FOUND
# lines come before this one, so it says the first finding again.
summary() { echo "check-brookfield-complete: $BAD finding(s); the first: $FIRST" >&2; }
for f in "$BF" "$AL" "$RP"; do
	[ -f "$f" ] || found "$f is missing"
done
[ "$BAD" -eq 0 ] || { summary; exit 1; }

mkdir -p "$STATE"

# 1. Sundays.
dates=$(grep -o '"date":"[0-9-]*"' "$BF" | cut -d'"' -f4 | sort -u)
if [ -f "$CHECKED" ] && [ -n "$(head -n 1 "$CHECKED")" ]; then
	start=$(head -n 1 "$CHECKED")
else
	start=$(date -u -d "$TODAY -14 days" +%F)
fi
ok=$start
gap=0
d=$(date -u -d "$start +1 day" +%F)
while [ "$d" \< "$TODAY" ]; do
	if [ "$(date -u -d "$d" +%u)" = 7 ]; then
		if [ -f "$IGNORE" ] && grep -qx "$d" "$IGNORE"; then
			[ "$gap" = 1 ] || ok=$d
		elif printf '%s\n' "$dates" | grep -qx "$d"; then
			[ "$gap" = 1 ] || ok=$d
		else
			gap=1
			near=$(printf '%s\n' "$dates" | awk -v d="$d" '
				BEGIN { cmd = "date -u -d \"" d " -3 days\" +%F"; cmd | getline lo; close(cmd)
				        cmd = "date -u -d \"" d " +3 days\" +%F"; cmd | getline hi; close(cmd) }
				$0 >= lo && $0 <= hi { s = s (s == "" ? "" : ", ") $0 }
				END { print s }')
			found "Sunday $d has no sermon row in sources/brookfield-first/rows.jsonl (rows within three days of it: ${near:-none}); a Sunday dated the Monday, or a video not yet listed"
		fi
	fi
	d=$(date -u -d "$d +1 day" +%F)
done
[ "$ok" = "$start" ] || printf '%s\n' "$ok" > "$CHECKED"

# 2. Morning RePhil's numbers.
# One line a file line: number, date, url (or share), whether the title prints "#number".
rp=$(awk '
	function field(s, k,   m) {
		if (match(s, "\"" k "\":\"[^\"]*\"")) { m = substr(s, RSTART, RLENGTH); sub("^\"" k "\":\"", "", m); sub("\"$", "", m); return m }
		return ""
	}
	{
		if (!match($0, /"number":[0-9]+/)) next
		n = substr($0, RSTART + 9, RLENGTH - 9) + 0
		title = field($0, "title"); date = field($0, "date"); url = field($0, "url")
		if (url == "") url = "-"
		byTitle = (index(title, "#" n) > 0 && title !~ ("#" n "[0-9]")) ? 1 : 0
		print n, date, url, byTitle
	}' "$RP")
if [ -n "$rp" ]; then
	printf '%s\n' "$rp" | sort -n -k1,1 -k2,2 | awk '
		{
			n = $1; date = $2; url = $3
			if (!(n in mindate) || date < mindate[n]) mindate[n] = date
			if (url != "-" && !((n, url) in seen)) { seen[n, url] = 1; urls[n]++ }
			if ($4 == 0 && !(n in counted)) { counted[n] = 1; bycount[++nb] = n " (dated " date ")" }
			if (!(n in has)) { has[n] = 1; order[++no] = n }
		}
		END {
			for (i = 1; i <= nb; i++) print "FOUND Morning RePhil number " bycount[i] " was numbered by count, not by title: its title does not print #" substr(bycount[i], 1, index(bycount[i], " ") - 1)
			prev = ""
			for (i = 1; i <= no; i++) {
				n = order[i]
				if (urls[n] > 1) print "FOUND Morning RePhil number " n " is repeated: " urls[n] " different videos carry it"
				if (prev != "") {
					for (g = prev + 1; g < n; g++) print "FOUND Morning RePhil number " g " is skipped (between " prev " and " n ")"
					if (mindate[n] < mindate[prev]) print "FOUND Morning RePhil numbers are out of date order: " n " is dated " mindate[n] ", before " prev " dated " mindate[prev]
				}
				prev = n
			}
		}' > "$STATE/.complete-rephil.$$"
	while IFS= read -r l; do found "${l#FOUND }"; done < "$STATE/.complete-rephil.$$"
	rm -f "$STATE/.complete-rephil.$$"
fi

# 3. A list that shrank.
rm -f "$COUNTS.new"
count() { grep -c . "$1" || true; }
for pair in "brookfield:$BF" "allennolan:$AL" "rephil:$RP"; do
	name=${pair%%:*}
	now=$(count "${pair#*:}")
	old=
	[ -f "$COUNTS" ] && old=$(sed -n "s/^$name //p" "$COUNTS" | head -n 1)
	case $old in
	'' | *[!0-9]*) new=$now ;;
	*)
		if [ "$now" -lt "$old" ]; then
			found "the $name list shrank: $now line(s) now, $old at the most seen before (the last refresh dropped $((old - now))); delete $COUNTS to accept a smaller list"
			new=$old
		else
			new=$now
		fi
		;;
	esac
	echo "$name $new" >> "$COUNTS.new"
done
mv "$COUNTS.new" "$COUNTS"

if [ "$BAD" -gt 0 ]; then
	summary
	exit 1
fi
echo "check-brookfield-complete: the lists are complete up to $TODAY; fine"
