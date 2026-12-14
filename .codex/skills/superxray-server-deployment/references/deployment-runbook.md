# 部署交付 Runbook（脱敏模板）

本文记录在役升级验收及新装交付格式。真实服务器值只保存在受保护的运维目录或密码管理器中。只读取本次变更所需的字段，禁止将含凭据的搜索结果或日志原文回显到会话。

## 在役升级记录

按[本地作业与回滚手册](../../../../docs/systemd-upgrade.md)执行。已有节点使用原账户，只填下表及适用的业务验证项，跳过新装交付模板。缺失项标记为未知并说明原因。停服前三行必须有可核验证据。

| 阶段 | 脱敏交接项 |
| --- | --- |
| 准备 | 匿名节点、唯一变更编号、UTC 起点、架构、旧版与目标版摘要、受限备份索引、副本迁移与恢复策略 |
| 外部基线 | 独立监控机、采样时间、TLS、依赖预期、业务基线、告警接收验证、静默到期时间 |
| 停服前保护 | 升级与回滚 unit、timer 的 active/waiting、触发对象与下一触发时刻、确认截止时间、恢复期限、演练结果 |
| 本机执行 | 作业退出状态、停机快照完整性、迁移结果、实际进程摘要、启动时间、监听、计量与重启次数 |
| 外部验收 | 切换后样本数、首次失败及首次业务成功时间、订阅正文与诊断、出口及适用的 UDP 结果 |
| 最终结论 | 已确认、已回滚或待接管，最终版本、停服时长、业务中断时长、定时器解除或触发证据、原截止时刻后复测结果 |

## 标准订阅交付格式

新服务器交付必须输出以下文本（真实值只放在受保护的本地 manifest 中）：

```text
面板安装完成！   <COUNTRY> <SERVER_IP>

https://<PANEL_HOST>:<WEB_PORT><WEB_BASE_PATH>/
用户名: <PANEL_USERNAME>
密码: <PANEL_PASSWORD>

URI/Base64:
https://<PUBLIC_HOST>:<SUB_PORT>/sub/<MAIN_SUB_ID>

Xray JSON:
https://<PUBLIC_HOST>:<SUB_PORT>/json/<MAIN_SUB_ID>

Clash/Mihomo:
https://<PUBLIC_HOST>:<SUB_PORT>/clash/<MAIN_SUB_ID>

SOCKS5 订阅
协议: SOCKS5
主机: <SOCKS_HOST>
端口: <SOCKS_PORT>
用户名: <SOCKS_USERNAME>
密码: <SOCKS_PASSWORD>
SOCKS5 订阅链接: https://<PUBLIC_HOST>:<SUB_PORT>/clash/<SOCKS_SUB_ID>
三个月有效期（UTC 到期: <YYYY-MM-DD HH:MM:SS>） https://<PUBLIC_HOST>:<SUB_PORT>/clash/<THREE_MONTH_SUB_ID>
六个月有效期（UTC 到期: <YYYY-MM-DD HH:MM:SS>） https://<PUBLIC_HOST>:<SUB_PORT>/clash/<SIX_MONTH_SUB_ID>

终端侧 DNS/WebRTC 自查（第三方指南）: https://github.com/ryuu-restart/agent-route/blob/master/docs/DNS-WEBRTC.md
```

字段约束：

1. URI/JSON/Clash 三段使用长期主节点的同一 `subId`；
2. 三个月/六个月行使用各自期限 client 的 `/clash/<subId>`，不要复用长期 `subId`；
3. 有效证书环境下全部使用 `https://`，并确认 `subJsonEnable=true`；
4. SOCKS5 段先给连接参数，再给长期账号自己的 Clash 订阅链接（`/clash/<SOCKS_SUB_ID>`），不附加限时 SOCKS5 链接；
5. UTC 到期时间由 `expiryTimeMs / 1000` 转换，格式固定为 `YYYY-MM-DD HH:MM:SS`；
6. 六个订阅链接加面板共七个部署入口。用 GET 核验面板最终登录页或已登录页面，以及各订阅的节点内容。有效期、诊断计数及代理链路需另行实测。
7. 末尾只附公开的终端侧 DNS/WebRTC 自查外链，不添加浏览器设置或第三方规则，也不把它标成“已验证”。

## 交付渲染与审计校验输入

[交付渲染器](../scripts/render_subscription_delivery.py)读取顶层 `host`、`panel`（url、username、password）、`subscriptions`（main、threeMonth、sixMonth）和 `socks5`（username、password）。`ports.subscription` 默认 2096，`socks5.port` 默认 1080，现场端口不同需显式填入。每个订阅对象和 SOCKS5 账号提供自己的 `subId` 或对应格式的 URL。两个期限另需填写 `expiryTimeMs` 或带时区的 `expiresUtc`。可在受保护的本机目录用 `--redact` 预览字段和期限。

以下是[审计校验器](../scripts/validate_deployment_outputs.py)使用的脱敏示例。示例用虚构日期与计数演示校验格式。交付时填写实际采集的架构、服务、端口、到期时间与诊断计数。

```json
{
  "server": {
    "host": "<SERVER_IP>",
    "arch": "amd64",
    "panelVersion": "<PANEL_VERSION>",
    "xrayVersion": "<XRAY_VERSION>"
  },
  "service": {
    "systemd": "active",
    "xray": "running",
    "tlsVerified": true,
    "ports": {
      "web": "<WEB_PORT>",
      "subscription": "<SUB_PORT>",
      "xray": "<XRAY_PORT>",
      "socks5": "<SOCKS_PORT>"
    }
  },
  "subscriptions": {
    "threeMonth": {
      "expiryTimeMs": 4078684800000,
      "expiresUtc": "2099-04-01T00:00:00Z",
      "clashUrl": "<REDACTED_SUBSCRIPTION_URL>",
      "diagnostic": {"outputNodes": 1, "skippedNodes": 0}
    },
    "sixMonth": {
      "expiryTimeMs": 4086547200000,
      "expiresUtc": "2099-07-01T00:00:00Z",
      "clashUrl": "<REDACTED_SUBSCRIPTION_URL>",
      "diagnostic": {"outputNodes": 1, "skippedNodes": 0}
    }
  },
  "socks5": {
    "host": "<SOCKS_HOST>",
    "port": 1080,
    "username": "<SOCKS_USERNAME>",
    "password": "<SOCKS_PASSWORD>",
    "uri": "socks5://<SOCKS_USERNAME>:<SOCKS_PASSWORD>@<SOCKS_HOST>:1080"
  }
}
```

`<REDACTED_SUBSCRIPTION_URL>`、`<SOCKS_PASSWORD>` 等占位符是故意保留的。若要在受保护的本地目录保存实际 manifest，可保留同样字段，但不能把该文件复制到 Git 工作树或交付报告。

默认校验器要求 manifest 脱敏；只有在受保护的本地运维目录中核对实际值时，才显式使用 `--allow-secrets`，且命令输出仍不会打印密码：

```powershell
python .codex/skills/superxray-server-deployment/scripts/validate_deployment_outputs.py --manifest <private-manifest.json> --allow-secrets
```

## 三个月/六个月检查表

1. 每个期限有独立 `subId` 或独立入站，不能把一个永久 SOCKS5 账号伪装成两个期限链接。
2. `expiryTimeMs` 是整数毫秒，不是秒，也不是字符串日期。
3. 到期时间按日历月计算：起始时间分别执行 `AddDate(0, 3, 0)` 和 `AddDate(0, 6, 0)`；同时记录 UTC 字符串。
4. 通过 GET 请求 `/clash/<subId>`，解析 YAML 节点；再 GET `/clash/<subId>/diagnose`，确认 `outputNodes` 和 `skippedNodes`。
5. Clash 与 Mihomo 使用同一个 Clash YAML URL；不要为两个客户端伪造两种不同的订阅协议。

## 通用 SOCKS5 检查表

Mixed 入站最小设置应满足：

```json
{
  "protocol": "mixed",
  "listen": "0.0.0.0",
  "port": "<SOCKS_PORT>",
  "settings": {
    "auth": "password",
    "accounts": [
      {
        "user": "<SOCKS_USERNAME>",
        "pass": "<SOCKS_PASSWORD>",
        "subId": "<SOCKS_SUB_ID>",
        "enable": true
      }
    ],
    "udp": true
  }
}
```

标准交付文本输出表单字段和该账号的 Clash 订阅链接。审计校验器另外检查 SOCKS5 URI。URI 中的用户名和密码分别做 URL 编码，客户端表单填写原值。用交互式输入配合 `curl --socks5-hostname` 验证远程 DNS 和实际出口：

```bash
read -r -p 'SOCKS username: ' SOCKS_USERNAME
read -r -s -p 'SOCKS password: ' SOCKS_PASSWORD; printf '\n'
curl --socks5-hostname '<SOCKS_HOST>:<SOCKS_PORT>' \
  --proxy-user "${SOCKS_USERNAME}:${SOCKS_PASSWORD}" https://api.ipify.org
unset SOCKS_USERNAME SOCKS_PASSWORD
```

## 服务器巡检证据

对 systemd 部署先用 `systemctl cat x-ui` 核对当前 `ExecStart` 和 `EnvironmentFile`（记录时脱敏）。仓库的 Debian、RHEL、Arch 模板分别读取 `/etc/default/x-ui`、`/etc/sysconfig/x-ui`、`/etc/conf.d/x-ui`。在役升级时只由目标机升级作业在服务相同的工作目录和数据库环境中调用面板二进制执行迁移。`/usr/bin/x-ui` 是菜单入口。Alpine 使用 OpenRC。

保留命令和脱敏结果：

```bash
systemctl is-active x-ui.service
ps -eo pid,comm | grep -E 'x-ui|xray'
ss -lntp | grep -E ':(<WEB_PORT>|<SUB_PORT>|<SOCKS_PORT>|<XRAY_PORT>)'
# settings.udp=true 或协议需要 UDP 时追加
ss -lunp | grep -E ':(<SOCKS_PORT>|<XRAY_PORT>)'
journalctl -u x-ui.service --since '5 min ago' --no-pager
```

Xray 的“启动成功”日志可能以 warning 级别出现；重启竞态也可能短暂记录 `xray is not running`。以随后进程、监听端口和代理链路为准，并记录首个持续性错误。

## 反向代理要求

对于 `/sub/`、`/json/`、`/clash/`，请求主机优先取可信直接代理提供的有效 `X-Forwarded-Host`，其次取请求的有效 `Host`。客户端地址头不参与主机选择。以下为标准 HTTPS 端口的反代配置示例；使用非默认外部端口的部署应保留正确的公开端口。

```nginx
proxy_set_header Host $host;
proxy_set_header X-Forwarded-Host $host;
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
```

分别核对两项结果。生成分享 URL 时，`BuildURLs` 优先使用对应的 `subURI`、`subJsonURI`、`subClashURI`。订阅正文中的节点地址则按协议生成：例如 Clash 节点优先取有效的 `externalProxy` 目标；未配置该列表时使用具体的入站 `listen`，监听为空或通配地址时使用请求主机。用 GET 回读 YAML 的 `server` 和 `port`，再通过该节点执行连通性验证。[主机与 URL 构造](../../../../sub/subService.go) · [Clash 节点生成](../../../../sub/subClashService.go)

## 回滚记录

记录以下内容但脱敏：

- 上一版本 commit、面板版本和 Xray 版本；
- 数据库/证书/二进制备份位置；
- 首个错误和最小复现命令；
- 回滚触发方式、作业状态、数据库保留或恢复依据、新增写入核对结果，以及恢复后的 `systemctl`、`ss`、订阅诊断和代理出口结果。
