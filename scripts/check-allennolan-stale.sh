#!/bin/sh
# Exit non-zero when allennolan's YouTube list was last refreshed more than 27
# days ago, or never (no stamp, or one that is not a number).
#
#   scripts/check-allennolan-stale.sh
#
# The stamp is $SERMON_INDEX_HOME/.local/state/sermon-index/allennolan-refreshed,
# written by scripts/refresh-allennolan.sh only after a good run. YouTube lets
# the data be kept 30 days; the refresh runs every week, so 27 means three runs
# in a row failed. The Laptop's sermon-index-allennolan-stale.timer runs this
# daily, and its OnFailure= tells the Mayor. STALE_DAYS changes the 27.
set -eu

H=${SERMON_INDEX_HOME:-$HOME}
STAMP=$H/.local/state/sermon-index/allennolan-refreshed
STALE_DAYS=${STALE_DAYS:-27}

stale() { echo "check-allennolan-stale: $*" >&2; exit 1; }

[ -f "$STAMP" ] || stale "no refresh stamp at $STAMP: the list has never been refreshed here (run scripts/refresh-allennolan.sh)"
at=$(head -n 1 "$STAMP")
case $at in
'' | *[!0-9]*) stale "$STAMP does not hold an epoch second: $at" ;;
esac
now=$(date +%s)
age=$((now - at))
if [ "$age" -gt $((STALE_DAYS * 86400)) ]; then
	stale "the last good refresh of the allennolan YouTube list was $((age / 86400)) days ago ($(date -u -d "@$at" +%F)); YouTube allows 30. Run scripts/refresh-allennolan.sh and read the journal: journalctl --user -u sermon-index-allennolan-refresh"
fi
echo "check-allennolan-stale: the last good refresh was $((age / 86400)) days ago; fine"
