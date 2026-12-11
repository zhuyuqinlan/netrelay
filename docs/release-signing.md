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

## 5. Windows Authenticode 签名（SignPath Foundation）

Windows 产物通过 [SignPath Foundation](https://signpath.org/) 的托管签名服务签名，不在仓库或 CI 中保存 PFX 私钥。

### 5.1 前置条件

1. 在 https://signpath.org/ 申请 Foundation 项目（要求公开仓库、开源许可证，审批需要时间）；
2. 审批通过后在 SignPath 创建 Project、Signing Policy 与 Artifact Configuration；
3. Artifact Configuration 需要匹配上传 artifact 根目录下的任意 `*.exe`：
   - 第一次请求提交 `netrelay-client.exe`；
   - 第二次请求提交 `*-setup.exe`（NSIS 安装包）。
   同一个 configuration 即可处理两类产物（根类型为 GitHub artifact 的 zip，内含 PE 文件）。

### 5.2 GitHub 配置

| 类型 | 名称 | 说明 |
|---|---|---|
| Secret | `SIGNPATH_API_TOKEN` | SignPath API Token（submitter 权限） |
| Variable | `SIGNPATH_ORGANIZATION_ID` | 组织 ID |
| Variable | `SIGNPATH_PROJECT_SLUG` | 项目 slug |
| Variable | `SIGNPATH_SIGNING_POLICY_SLUG` | 签名策略 slug |
| Variable | `SIGNPATH_ARTIFACT_CONFIG_SLUG` | 可选；留空使用默认 Artifact Configuration |

缺少任一必填项时 Windows 作业会在构建前明确失败。

### 5.3 CI 流程

1. 构建未签名的 `netrelay-client.exe` 并上传为 GitHub artifact；
2. 调用 `signpath/github-action-submit-signing-request@v3` 签名 exe；
3. 用签名后的 exe 调用 `makensis` 生成 NSIS 安装包；
4. 上传安装包并再次提交签名；
5. 把签名后的 exe 打进 `*-portable.zip`（绿色版）。

这保证 NSIS 内嵌的 exe 和安装包本身都有 Authenticode 签名。

### 5.4 本地/其他证书

如需改用自有 PFX，需要自行在 Windows 环境用 `signtool` 签名，并修改 `release.yml`；当前仓库只集成 SignPath Foundation。

## 6. 轮换密钥

1. 用 `gen-signing-key.sh` 生成新密钥（或指定新的 UID/目录）；
2. 更新 `GPG_PRIVATE_KEY`；
3. 发布后保留旧公钥至少一个版本，便于校验历史发行包。
