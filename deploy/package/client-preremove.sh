#!/bin/sh
# deb prerm / rpm %preun：停止 system 服务；升级时留下标记供 postinstall 恢复。
# user 服务由各用户自己的 systemd --user 管理，包脚本不处理。
set -e

if command -v systemctl >/dev/null 2>&1; then
  if systemctl is-active --quiet netrelay-client-cli.service; then
    touch /run/netrelay-client-cli.upgrade
    systemctl stop netrelay-client-cli.service >/dev/null 2>&1 || true
  fi
fi

exit 0
