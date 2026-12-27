#!/bin/sh
# Update the evcc package from the configured apt sources. Runs as root.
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
	echo "ERROR: found files of a manual installation, run 'sudo apt install evcc' once in a terminal" >&2
	exit 1
fi

apt-get -o DPkg::Lock::Timeout=120 update
apt-get -o DPkg::Lock::Timeout=120 install --only-upgrade --no-remove -y evcc
