#!/bin/sh
# deb prerm / rpm %preun：停止服务；升级时留下标记供 postinstall 恢复。
set -e

if command -v systemctl >/dev/null 2>&1; then
  if systemctl is-active --quiet netrelay-server.service; then
    touch /run/netrelay-server.upgrade
    systemctl stop netrelay-server.service >/dev/null 2>&1 || true
  fi
fi

exit 0
