#!/bin/sh
# deb postrm / rpm %postun：刷新 systemd；彻底卸载时取消 system 服务开机自启。
set -e

rm -f /run/netrelay-client-cli.upgrade

if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  case "${1:-}" in
    0|remove|purge)
      systemctl disable netrelay-client-cli.service >/dev/null 2>&1 || true
      ;;
  esac
fi

exit 0
