#!/bin/bash
# LOGIN is user:password. ROOT_PASSWORD makes sudo ask for that one instead.
set -eu
user=${LOGIN%%:*}
if [ "$user" != root ]; then
  useradd -m -s /bin/bash "$user"
  echo "$user ALL=(ALL) ALL" >/etc/sudoers.d/user
fi
echo "$LOGIN" | chpasswd
if [ -n "${ROOT_PASSWORD:-}" ]; then
  echo "root:$ROOT_PASSWORD" | chpasswd
  echo "Defaults rootpw" >/etc/sudoers.d/rootpw
fi
printf 'PermitRootLogin yes\n%s\n' "${SSHD_EXTRA:-}" >/etc/ssh/sshd_config.d/test.conf
# setup reloads sshd through its pid file, as on systems without systemd.
exec /usr/sbin/sshd -D -e
