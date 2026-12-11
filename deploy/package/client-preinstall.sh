#!/bin/sh
# deb preinst / rpm %pre：创建 netrelay 系统用户与组（幂等）。
set -e

if ! getent group netrelay >/dev/null 2>&1; then
  groupadd --system netrelay 2>/dev/null || addgroup --system netrelay
fi
if ! getent passwd netrelay >/dev/null 2>&1; then
  useradd --system --gid netrelay --home-dir /var/lib/netrelay \
    --shell /usr/sbin/nologin --comment "NetRelay client" netrelay 2>/dev/null \
    || adduser --system --ingroup netrelay --home /var/lib/netrelay \
      --no-create-home --disabled-login --gecos "NetRelay client" netrelay
fi

exit 0
