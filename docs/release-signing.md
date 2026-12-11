# 发布签名

NetRelay 的 Linux deb/rpm 发行包由 CI 使用同一把 GPG 密钥签名，公钥以
`netrelay-signing-key.asc` 随 Release 发布。桌面端 Linux 的 deb/rpm 也在同一
verify 作业中签名。

## 1. 生成发布密钥

```bash
./scripts/gen-signing-key.sh
```

默认在 `~/.config/netrelay/release-signing/` 生成：

- `private.asc`：签名私钥，**只放进 GitHub secret**，不要提交。
- `public.asc`：公钥，可由脚本输出指纹核对。

也支持用已有密钥，只需保证它是可导出的签名密钥。CI 不处理口令输入，
推荐使用无口令密钥并由 GitHub secret 保护；若私钥带口令，签名会因无法输入
pinentry 而失败。

## 2. 配置 GitHub Actions secret

在仓库 `Settings -> Secrets and variables -> Actions` 添加：

| Secret | 必填 | 说明 |
|---|---|---|
| `GPG_PRIVATE_KEY` | 是 | `private.asc` 的完整 ASCII armor 内容，也支持 base64 |
| `GPG_PASSPHRASE` | 否 | 当前工作流未使用；建议无口令密钥 |

没有 `GPG_PRIVATE_KEY` 时，Release 的 verify 作业会明确失败，不会产出未签名发行包。

## 3. CI 流程

`release.yml` 的 verify 作业：

1. 下载全部构建产物；
2. 导入 `GPG_PRIVATE_KEY`，导出公钥到 `dist/netrelay-signing-key.asc`；
3. `scripts/sign-artifacts.sh` 为所有 `.deb` 和 `.rpm` 签名：
   - deb：`debsigs --sign=origin`，签名成员 `_gpgorigin`；
   - rpm：`rpmsign --addsign`；
4. `scripts/verify-signatures.sh` 校验每个包的签名及密钥指纹；
5. 生成 `SHA256SUMS`，与其他产物一起发布。

签名脚本幂等：已带签名的包会被跳过。

## 4. 用户校验

```bash
# 导入公钥
gpg --import netrelay-signing-key.asc
sudo rpm --import netrelay-signing-key.asc   # Fedora/RHEL 安装 rpm 前

# rpm
rpm --checksig netrelay-server-<version>-linux-amd64.rpm

# deb（脚本随 Release 提供）
gpg --import netrelay-signing-key.asc
./netrelay-verify-deb-signature.sh netrelay-server-<version>-linux-amd64.deb
```

`debsigs` 对 `debian-binary`、`control.tar.*`、`data.tar.*` 的字节流做分离签名；
`verify-deb-signature.sh` 按相同顺序拼接后调用 `gpg --verify`，不依赖
`debsig-verify` 的 policy 配置。

## 5. Windows Authenticode 签名

Windows 桌面产物需要代码签名证书（PFX）：

| Secret | 必填 | 说明 |
|---|---|---|
| `WINDOWS_CERTIFICATE` | 是 | PFX 文件的 base64（`base64 -w0 cert.pfx`） |
| `WINDOWS_CERTIFICATE_PASSWORD` | 是 | PFX 口令 |

`release.yml` 的 Windows 作业会：

1. 用 `signtool` 签 `netrelay-client.exe`；
2. 用签名后的 exe 重新调用 `makensis` 生成 NSIS 安装包；
3. 签 NSIS 安装包；
4. 把签名后的 exe 打进 `*-portable.zip`（绿色版）。

缺少 `WINDOWS_CERTIFICATE` 时 Windows 作业会明确失败，不会发布未签名的 exe/安装包。

## 6. 轮换密钥

1. 用 `gen-signing-key.sh` 生成新密钥（或指定新的 UID/目录）；
2. 更新 `GPG_PRIVATE_KEY`；
3. 发布后保留旧公钥至少一个版本，便于校验历史发行包。
