---
name: superxray-server-deployment
description: "Upgrade or recover SuperXray on Linux using a server-local systemd job, an independent rollback timer and external monitoring. Use for SSH disconnects, deployment verification, incident reviews, new installations and Clash/Mihomo or SOCKS5 delivery."
---

# SuperXray 服务器部署与交付

## 目的

分别验证代码发布、目标机运行和用户访问。已有 systemd 节点升级按[在役升级流程](#在役-systemd-升级必读)执行，保留现有账号、配额和订阅。只有新装或明确要求新增交付时才创建账户和渲染交付文本。新装交付清单包含以下内容。

- 长期、三个月和六个月的 Clash/Mihomo 订阅入口、到期时间和诊断计数；
- 一个长期 SOCKS5 的主机、端口、用户名、密码和 URI 格式；
- 面板、Xray、订阅服务、监听端口、TLS 握手和实际代理出口状态；
- 首个错误、回滚点和未验证项。

真实服务器 IP、订阅 ID、订阅 URL、用户名、密码、UUID、面板路径、Cookie、私钥和原始日志只能放在受保护的本地运维目录或密码管理器中，不得写入仓库、`.codex`、Issue、截图或公开报告。

## 何时使用

- 推送 `main` 后把新版本部署到一台或多台 Linux 服务器；
- 需要一次性生成三个月/六个月订阅和通用 SOCKS5 参数；
- 线上部署后检查服务、端口、证书、订阅内容、Xray 链路和日志；
- 复盘部署失败、订阅地址漂移、证书异常、端口冲突或 SSH/脚本问题。

## 在役 systemd 升级必读

先读[在役实例升级手册](../../../docs/systemd-upgrade.md)、[外部验收条件](../../../docs/operations-readiness.md#升级期间的外部验收)和[交接记录](references/deployment-runbook.md#在役升级记录)。不得用 SSH 前台脚本、`trap`、`nohup`、`x-ui update` 或一键安装器直接串接停服、迁移和启动。

1. 按下方第 1–3 步核对主机、正式版资产和 SHA-256。备份并演练副本迁移，确定保留新增写入的回退策略。准备受保护、可脱离 SSH 独立运行的切换、回滚、确认入口。仓库未自动安装这些作业。
2. **停服前逐项取证。** 独立监控机已采集用户路径基线并能告警。回滚作业已通过系统级 `systemd-run --on-active` 或等效独立 timer 排期，核实 `active/waiting`、触发对象、触发时间及恢复预算。服务器本地升级作业具备互斥、限时、持久阶段和幂等保护。任一项缺失时保持旧服务运行，先补齐条件。
3. 由系统级 systemd 作业执行停服、停机快照、切换、迁移、启动与限时自检。跳过新装步骤 4–6。SSH 断连或返回不确定时，持续外部监测，按原编号核对作业、timer、服务、持久状态和 UTC 日志，禁止重新提交切换。
4. 按第 7–9 步核对启用的业务。外部连续就绪、已有订阅和实际出口验收通过后，由确认作业在锁内核对本次版本、编号、时限和外部证据，先写入确认再解除 timer。任何关键失败立即触发本地回滚，未确认到期自动回滚。采集缺失、迁移成功或单次 200 均不能解除保护。
5. 记录停服至启动、停服至业务恢复的时长与最终版本。观察到原回滚时刻之后，复查服务重启次数、错误、计量和外部状态。回滚超时或失败立即告警并经带外控制台接管。使用在役升级记录替代新装步骤 10。

## 首次安装和业务验收

1. **划定范围和回滚点**：先记录当前 commit、版本、目标架构、部署方式、服务器快照/数据库备份位置和未提交的无关改动。不要为了“清理工作区”回滚用户已有改动。
2. **核对发布产物**：读取 `config/version`、`CHANGELOG.md` 和 Release 资产；目标服务器先执行 `uname -m`，将 `x86_64` 映射到 `amd64`，将 `aarch64/arm64` 映射到 `arm64`。不要把错误架构的面板或 Xray 二进制上传到服务器。
3. **安全连接服务器**：优先使用 SSH key；密码只能由交互式提示或受保护的凭据注入提供，不能写入命令行、脚本、日志或 Git。固定并核对主机指纹；Windows OpenSSH 遇到 `known_hosts` 权限错误时使用临时受保护的 known-hosts 文件，不能为了省事关闭主机校验。
4. **首次安装**。核实目标为空库，在安装目录执行面板二进制的 `migrate`，默认命令为 `/usr/local/x-ui/x-ui migrate`。自定义安装路径取 `XUI_MAIN_FOLDER`。按实际服务配置数据库和环境，Debian、RHEL、Arch 的 unit 分别读取 `/etc/default/x-ui`、`/etc/sysconfig/x-ui`、`/etc/conf.d/x-ui`。通过该二进制的 `setting` 配置初始账号和面板路径，重载 unit 后启动服务。Alpine 使用 OpenRC。
5. **创建主节点与期限订阅**：在同一个 VLESS（TLS Vision 或 Reality）入站内创建三个 client：长期（`expiryTime=0`）、三个月、六个月，各自拥有独立 `subId`。`expiryTime` 是 Unix 毫秒；有效期按日历月 `AddDate(0, 3, 0)` / `AddDate(0, 6, 0)` 计算，同时记录 UTC 可读时间。不要把三个月/六个月放到 mixed/SOCKS5 入站：当前代码不会读取 `mixed` 入站 `settings.accounts[].expiryTime`。
   生成时记录同一个 `issuedAt`，分别计算 `issuedAt.AddDate(0, 3, 0)` 和 `issuedAt.AddDate(0, 6, 0)`，为每个期限分配独立客户端/subId，保存 Unix 毫秒后再用 GET 和 diagnose 回读核对。
6. **生成长期 SOCKS5**：使用 `mixed` 入站，在 `settings.accounts[]` 中创建一个启用的长期账号，并分配独立 `subId`。核对监听端口及防火墙，交付主机、端口、用户名、密码和该账号的 Clash 订阅链接。审计 manifest 同时记录与表单字段匹配的 `socks5://` URI，其中用户名和密码须分别 URL 编码。
7. **验证服务端运行态**：在服务器执行 `systemctl is-active x-ui.service`、`ss -lntp`、`journalctl -u x-ui.service --since "5 min ago"`，分别核对面板、订阅和 Xray TCP 监听；Mixed 设置 `udp: true` 时追加 `ss -lunp` 和云安全组/本机防火墙 UDP 检查。不要把 `x-ui` active 当成 Xray 入站可用的唯一证据。
8. **验证公网订阅**：用 GET 检查订阅和 `/<subId>/diagnose`。分别核对交付 URL 与响应中的节点协议、主机、端口及适用的认证字段。检查 `outputNodes >= 1`、`skippedNodes == 0`；需要 UDP 时再检查 `udpCapableNodes > 0`。订阅路由独立于 `webBasePath`。可信直接代理提供有效 `X-Forwarded-Host` 时采用该值，缺失或无效时使用有效请求 `Host`。`subURI/subJsonURI/subClashURI` 用于生成分享 URL。节点地址还取决于 `externalProxy` 和入站 `listen`，参见[反向代理与节点地址](references/deployment-runbook.md#反向代理要求)。完整模板另检查 DNS、rule-providers、sniffer 和规则顺序。
9. **验证实际代理链路**：通用 SOCKS5 至少从客户端运行一次 `curl --socks5-hostname` 到 `https://api.ipify.org`，出口应与预期服务器一致；再选择一个稳定 HTTPS 目标检查 HTTP 状态。Google 单一探测超时只能记录为该目标/线路结果，不能据此宣称 SOCKS5 服务失效。
10. **形成标准交付信息**：先调用 `scripts/render_subscription_delivery.py --manifest <private-delivery.json>` 生成“标准订阅交付格式”文本，再用 `scripts/validate_deployment_outputs.py` 检查脱敏 manifest；公开报告只保留占位符、状态、计数、到期时间和验证命令，不复制完整订阅响应、账号密码或原始日志。

## 标准订阅交付格式

[部署交付 Runbook](references/deployment-runbook.md) 维护唯一的文本范例和 manifest 字段说明。使用 [render_subscription_delivery.py](scripts/render_subscription_delivery.py) 生成文本。验收共 7 个部署入口，即面板、长期主节点的三种格式、SOCKS5 账号的 Clash 链接及两个期限的 Clash 链接。每个入口用 GET 验证，记录面板登录页重定向后的结果、各订阅的格式和诊断计数，以及 VLESS、SOCKS5 的实际代理结果。另附的第三方自查指南不计入部署入口。

## 期限订阅契约

当前订阅实现的关键事实：

- 普通客户端/入站的 `expiryTime` 由服务端过滤，单位为 Unix milliseconds；
- Mixed/HTTP 的 `settings.accounts[]` 目前按 `subId` 匹配账号，但不读取账号级 `expiryTime`；
- 标准部署把长期、三个月、六个月放在同一个 VLESS 入站的三个独立 client 中；SOCKS5 只有一个长期账号，不生成限时 SOCKS5 订阅，也不依赖 mixed 账号级到期；
- 到期时间应同时输出 `expiryTimeMs` 与 ISO 8601 UTC 字符串，并在验证时确认仍晚于当前时间；
- Clash 与 Mihomo 使用同一 `/clash/<subId>` YAML 入口，URI、JSON、Clash 端点均用 GET 验证。

## 常见踩坑与修正

| 现象 | 首个检查 | 修正 |
| --- | --- | --- |
| 面板 active 但节点不可用 | Xray 进程、入站端口、Xray 日志 | 分开检查 `systemctl`、`ps`、`ss` 和 Xray 重启结果 |
| `systemctl` 提示 unit changed on disk | `systemctl status` 首行 | `systemctl daemon-reload` 后再重启 |
| 重启日志出现 `xray is not running` | 随后进程与监听端口 | 若随后 Xray 进程和端口正常，把它记录为重启竞态；若持续出现再排查配置/权限 |
| 订阅返回 200 但客户端无节点 | GET 正文与 diagnose | 解析协议字段和 `outputNodes/skippedNodes`，不要只看状态码 |
| 订阅可访问，但节点主机与预期不同 | 节点的 `externalProxy.dest`、入站 `listen`、可信转发头与请求 `Host` | 对照实际生成的节点字段修正对应来源，再 GET 验证 |
| 用 HEAD 检查订阅失败 | 路由定义 | 改用 GET；订阅服务没有 HEAD 路由 |
| 三/六个月链接到期不一致 | `expiryTime` 单位和计算方式 | 写入 Unix 毫秒，按日历月计算，分别核对 UTC 时间 |
| Mixed 多账号没有分别到期 | `accounts[].expiryTime` 是否被读取 | 目前拆成独立入站/subId，或先扩展代码并补测试 |
| 本地 Xray 测试启动失败 | 本地端口占用 | 启动前探测空闲端口；不要固定复用已被占用的端口 |
| 证书菜单显示成功但 HTTPS 失败 | 实际 TLS 握手 | 用 `curl -fsS` 或 `openssl s_client` 验证证书链、SAN 和域名/IP 一致性 |
| 服务器能开面板但公网订阅失败 | 安全组、防火墙、监听地址 | 同时检查云安全组、本机防火墙、`ss` 和公网 GET |
| SSH 中断、返回码不明或迁移完成后面板不可达 | 外部样本、变更编号、本地作业和回滚 timer | 保留保护，按[失联与恢复](../../../docs/systemd-upgrade.md#失联与恢复)查证，不在 SSH 内重放切换 |

## 最小验证命令

服务器端：

```bash
uname -m
systemctl is-active x-ui.service
ss -lntp | grep -E ':(<WEB_PORT>|<SUB_PORT>|<SOCKS_PORT>|<XRAY_PORT>)'
# 仅当 SOCKS/Mixed 或其他入站启用 UDP 时执行
ss -lunp | grep -E ':(<SOCKS_PORT>|<XRAY_PORT>)'
journalctl -u x-ui.service --since '5 min ago' --no-pager
```

客户端/公网端：

```bash
curl -fsS "https://<PUBLIC_HOST>:<SUB_PORT>/clash/<SUB_ID>"
curl -fsS "https://<PUBLIC_HOST>:<SUB_PORT>/clash/<SUB_ID>/diagnose"
read -r -p 'SOCKS username: ' SOCKS_USERNAME
read -r -s -p 'SOCKS password: ' SOCKS_PASSWORD; printf '\\n'
curl --socks5-hostname '<SOCKS_HOST>:<SOCKS_PORT>' --proxy-user "${SOCKS_USERNAME}:${SOCKS_PASSWORD}" https://api.ipify.org
unset SOCKS_USERNAME SOCKS_PASSWORD
```

上面的账号输入使用交互式读取；不要把真实密码替换进命令文本、Shell 历史或脚本。

提交前：

```powershell
python .codex/skills/superxray-server-deployment/scripts/validate_deployment_outputs.py --manifest <redacted-manifest.json>
python scripts/secret_scan.py
python .codex/skills/superxray-project-context/scripts/validate_codex_config.py
```

## 回滚

由本地回滚作业按持久阶段执行。先确认新服务和其他写入者已停。兼容时回退程序并保留当前数据库。仅在预先验证迁移不兼容且有新增数据保护方案时恢复一致停机快照，隔离失败库和全部 sidecar，恢复实际变更的程序与配置并复测。失败后保留现场，不删除数据库、不重置账号、不改写远程 tag。

## 参考

- `references/deployment-runbook.md`：脱敏交付 manifest、期限链接和 SOCKS5 输出模板。
- `docs/deployment.md`：安装、备份、证书、防火墙、Docker 与日常巡检。
- `docs/server-inbound-subscription-audit.template.md`：服务器订阅审计字段和脱敏边界。
- `sub/proxy_account_subscription.go`、`sub/subClashService.go`、`sub/subService.go`：订阅与 Mixed/SOCKS5 输出实现。
- `.codex/workflows/network-routing-debug-checklist.md`：客户端/中间设备/服务器双视角验证。
- `.codex/skills/superxray-release-cicd/SKILL.md`：Release 资产和回滚门禁。
