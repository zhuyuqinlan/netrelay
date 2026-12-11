#!/bin/sh
# deb postinst / rpm %post：准备数据目录并注册 systemd 单元。
# 默认不 enable、不启动，由用户自行决定。
set -e

install -d -o netrelay -g netrelay -m 0750 /var/lib/netrelay

if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  # 升级流程中服务曾被暂时停止，恢复运行。
  if [ -f /run/netrelay-client-cli.upgrade ]; then
    systemctl start netrelay-client-cli.service >/dev/null 2>&1 || true
    rm -f /run/netrelay-client-cli.upgrade
  fi
fi

cat <<'MSG'
NetRelay 命令行客户端已安装，命令：netrelay-client-cli

默认配置：/etc/netrelay/client.yaml
服务用户覆盖：/var/lib/netrelay/.config/netrelay/client.yaml
普通用户直接运行：netrelay-client-cli（优先读 ~/.config/netrelay/client.yaml）

systemd 服务默认 disable、未启动，按需启用：
  sudo systemctl enable --now netrelay-client-cli
  journalctl -u netrelay-client-cli -f

注意：system 服务以 netrelay 用户运行，不读取 sudo 调用者的 ~/.config。
MSG
exit 0
