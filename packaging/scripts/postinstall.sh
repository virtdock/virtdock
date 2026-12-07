#!/bin/sh
# Create the service user and give it access to libvirt and, where the
# distribution has one, the shadow group for PAM password checks.
set -e

if ! getent group virtdock >/dev/null; then
	groupadd --system virtdock
fi
if ! getent passwd virtdock >/dev/null; then
	useradd --system --gid virtdock --home-dir /var/lib/virtdock --no-create-home \
		--shell /usr/sbin/nologin --comment "virtdock" virtdock
fi
for g in libvirt shadow; do
	if getent group "$g" >/dev/null; then
		usermod -a -G "$g" virtdock
	fi
done
if ! getent group shadow >/dev/null; then
	echo "virtdock: /etc/shadow is readable by root only here, so the default PAM sign-in"
	echo "virtdock: needs virtdock to run as root. Either configure OAuth/OIDC sign-in in"
	echo "virtdock: /etc/virtdock/virtdock.yaml, or install the root drop-in:"
	echo "virtdock:   install -D -m644 /usr/share/doc/virtdock/root.conf.example /etc/systemd/system/virtdock.service.d/root.conf"
fi

# The config can hold OAuth client secrets.
chown root:virtdock /etc/virtdock /etc/virtdock/virtdock.yaml
chmod 0750 /etc/virtdock
chmod 0640 /etc/virtdock/virtdock.yaml

if [ -d /run/systemd/system ]; then
	systemctl daemon-reload >/dev/null 2>&1 || true
	# Restart on upgrade; on a fresh install, leave starting it to the admin.
	if systemctl is-active --quiet virtdock; then
		systemctl restart virtdock || true
	else
		echo "virtdock: edit /etc/virtdock/virtdock.yaml, then: systemctl enable --now virtdock"
	fi
fi
exit 0
