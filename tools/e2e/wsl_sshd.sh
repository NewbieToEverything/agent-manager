#!/bin/sh
# Starts sshd in the WSL machine of the Windows ssh client test. Runs as root in the folder with its key and build.
set -eu
install -m 0755 agent-manager-linux /usr/local/bin/agent-manager
install -d -m 0700 /root/.ssh
tr -d '\r' <am_ci.pub >/root/.ssh/authorized_keys
chmod 0600 /root/.ssh/authorized_keys
ssh-keygen -A
mkdir -p /run/sshd
/usr/sbin/sshd -p 2222 -o ListenAddress=127.0.0.1 -E /tmp/sshd.log
