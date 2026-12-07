#!/bin/sh
# /var/lib/virtdock (users, nodes, keys) and the virtdock user stay behind;
# remove them by hand if you are done with virtdock.
set -e
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload >/dev/null 2>&1 || true
fi
exit 0
