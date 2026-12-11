#!/bin/sh
# deb postinst / rpm %post：准备数据目录并注册 systemd 单元。
# 默认只 enable，不自动启动，避免在未配置密码/TLS 时直接暴露端口。
set -e

install -d -o netrelay -g netrelay -m 0750 /var/lib/netrelay

# 服务端配置可能包含连接密码：仅允许 netrelay 组读取。
if [ -f /etc/netrelay/server.yaml ]; then
  chown root:netrelay /etc/netrelay/server.yaml 2>/dev/null || true
  chmod 0640 /etc/netrelay/server.yaml 2>/dev/null || true
fi

if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl enable netrelay-server.service >/dev/null 2>&1 || true
  # 升级流程中 service 曾被暂时停止，恢复运行。
  if [ -f /run/netrelay-server.upgrade ]; then
    systemctl start netrelay-server.service >/dev/null 2>&1 || true
    rm -f /run/netrelay-server.upgrade
  fi
fi

cat <<'MSG'
NetRelay server 已安装并注册为 systemd 服务 netrelay-server。

默认配置：/etc/netrelay/server.yaml
用户覆盖：~/.config/netrelay/server.yaml（存在时优先）

服务已 enable，但默认未启动。请先按需修改 listen / password / TLS，
再启动；未配置前重启可能直接暴露明文端口：
  sudo systemctl start netrelay-server
  sudo systemctl disable netrelay-server   # 如不希望开机自启

日志：journalctl -u netrelay-server -f
MSG
exit 0
