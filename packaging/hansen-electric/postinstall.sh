
# the look now comes with the package, drop the one from install-hansen-electric.sh.
# Keep its drop-in if it also replaces older start options.
OLD_LOOK=/etc/systemd/system/evcc.service.d/zz-hansen-electric.conf
if [ "$1" = "configure" ] && [ -f "$OLD_LOOK" ] && ! grep -q '^ExecStart=' "$OLD_LOOK"; then
	rm -f "$OLD_LOOK"
	rm -rf /etc/evcc-brand
	if [ -d /run/systemd/system ]; then
		systemctl --system daemon-reload > /dev/null || true
		deb-systemd-invoke try-restart evcc.service > /dev/null || true
	fi
fi
