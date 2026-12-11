#!/bin/sh
# deb postinst / rpm %post：准备数据目录并注册 systemd 服务 netrelay-cli。
# 默认 enable 但不自动启动，避免使用示例地址或未配置的映射直接跑起来。
set -e

install -d -o netrelay -g netrelay -m 0750 /var/lib/netrelay

if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl enable netrelay-cli.service >/dev/null 2>&1 || true
  if [ -f /run/netrelay-cli.upgrade ]; then
    systemctl start netrelay-cli.service >/dev/null 2>&1 || true
    rm -f /run/netrelay-cli.upgrade
  fi
fi

cat <<'MSG'
NetRelay 命令行客户端已安装，并注册为 systemd 服务 netrelay-cli。

命令：netrelay-client-cli（别名 netrelay-cli）
默认配置：/etc/netrelay/client.yaml
用户覆盖：~/.config/netrelay/client.yaml（存在时优先）

服务已 enable，但默认未启动。请先修改 server.url / password / mappings，再启动：
  sudo systemctl start netrelay-cli
  sudo systemctl disable netrelay-cli   # 如不希望开机自启

日志：journalctl -u netrelay-cli -f
MSG
exit 0
