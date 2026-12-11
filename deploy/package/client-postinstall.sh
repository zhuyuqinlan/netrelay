#!/bin/sh
# deb postinst / rpm %post：准备数据目录并注册 systemd 单元。
# 默认不 enable、不启动；system 与 user 两种单元由用户自行选择启用。
set -e

install -d -o netrelay -g netrelay -m 0750 /var/lib/netrelay

if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  # 升级流程中 system 服务曾被暂时停止，恢复运行。
  if [ -f /run/netrelay-client-cli.upgrade ]; then
    systemctl start netrelay-client-cli.service >/dev/null 2>&1 || true
    rm -f /run/netrelay-client-cli.upgrade
  fi
fi

cat <<'MSG'
NetRelay 命令行客户端已安装，命令：netrelay-client-cli

默认配置：/etc/netrelay/client.yaml
用户覆盖：~/.config/netrelay/client.yaml（存在时优先）

服务默认 disable、未启动，可选择：
  1) system 服务（以 netrelay 用户运行，需要 root）：
       sudo systemctl enable --now netrelay-client-cli
  2) user 服务（以当前用户运行，无需 root，推荐）：
       systemctl --user enable --now netrelay-client-cli
       loginctl enable-linger $USER   # 未登录时也保持运行（可选）

日志：
  journalctl -u netrelay-client-cli -f          # system
  journalctl --user -u netrelay-client-cli -f   # user
MSG
exit 0
