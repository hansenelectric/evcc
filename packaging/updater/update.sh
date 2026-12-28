#!/bin/sh
# Update evcc to the latest Hansen Electric release. Runs as root.
set -e

export DEBIAN_FRONTEND=noninteractive

# postinstall.sh asks what to do with leftovers of a manual installation.
# Nobody can answer here, so stop before the running evcc is touched.
KEEP_ETC_SERVICE=0
KEEP_USR_LOCAL_BIN=0
if [ -f /etc/evcc-userchoices.sh ]; then
	. /etc/evcc-userchoices.sh
fi
if { [ -f /etc/systemd/system/evcc.service ] && [ "$KEEP_ETC_SERVICE" -eq 0 ]; } ||
	{ [ -f /usr/local/bin/evcc ] && [ "$KEEP_USR_LOCAL_BIN" -eq 0 ]; }; then
	echo "ERROR: found files of a manual installation, install the package once in a terminal" >&2
	exit 1
fi

BASE="${EVCC_UPDATE_URL:-https://github.com/hansenelectric/evcc/releases/latest/download}"
DEB="evcc_$(dpkg --print-architecture).deb"

DIR=$(mktemp -d)
trap 'rm -rf "$DIR"' EXIT

/usr/lib/apt/apt-helper download-file "$BASE/checksums.txt" "$DIR/checksums.txt"
SUM=$(awk -v f="$DEB" '$2 == f { print $1 }' "$DIR/checksums.txt")
if [ -z "$SUM" ]; then
	echo "ERROR: no checksum for $DEB" >&2
	exit 1
fi
/usr/lib/apt/apt-helper download-file "$BASE/$DEB" "$DIR/$DEB" "SHA256:$SUM"

if [ "$(dpkg-deb -f "$DIR/$DEB" Package)" != evcc ]; then
	echo "ERROR: $DEB is not an evcc package" >&2
	exit 1
fi

NEW=$(dpkg-deb -f "$DIR/$DEB" Version)
OLD=$(dpkg-query -W -f '${Version}' evcc)
if ! dpkg --compare-versions "$NEW" gt "$OLD"; then
	echo "evcc $OLD is up to date, latest release is $NEW"
	exit 0
fi

# keep apt upgrade from replacing this edition with the stock package
apt-mark hold evcc
dpkg -i "$DIR/$DEB"
