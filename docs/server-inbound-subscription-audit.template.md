# Server Inbound And Subscription Audit Template

> This template is intentionally redacted. Do not store real subscription URLs, `subId`, client UUIDs, panel base paths, private key paths, proxy usernames, proxy passwords, emails, cookies, tokens, or database contents in the repository.
> 订阅诊断与摘要核对日期为 2026-12-10。本文提供审查模板，现场实测结果由采集方填写。服务端依据为 `sub/sub.go`、`sub/subController.go`、`sub/subscription_diagnostic.go`、`web/service/xray.go` 和 `web/service/database_import.go`，网关界面依据为 `frontend/src/utils/gatewayEgressMvp.ts`。

## Scope

- Server: `<SERVER_IP>`
- Time: `<UTC_TIMESTAMP>`
- Mode: read-only unless the change window explicitly allows mutation
- Operator: `<OPERATOR>`
- Deployment / version: `<systemd|docker>` / `<PANEL_VERSION_AND_XRAY_VERSION>`
- Evidence time and vantage point: `<CLIENT|ROUTER|SERVER>` / `<TIMESTAMP>`

## Service State

- x-ui service: `<active|inactive|failed>`
- Web port: `<WEB_PORT>`
- Subscription port: `<SUB_PORT>`
- Inbound port: `<INBOUND_PORT>`
- Panel and Xray process state are recorded separately: `<PANEL_STATE>` / `<XRAY_STATE>`
- Actual config / DB paths: `<REDACTED_LOCAL_PATHS>`
- Installed core version / target compatibility: `<XRAY_VERSION>` / `<RESULT>`
- Trusted reverse-proxy CIDRs / direct caller header rejection: `<REDACTED_POLICY>` / `<RESULT>`

`SUPERXRAY_TRUSTED_PROXY_CIDRS` 未设置时仅信任 loopback；反向代理、客户端 IP 与生成链接的 scheme/host 应按真实 TCP peer 验证。项目版本与上游集成版本不同，分别记录 `config/version`、已运行面板版本与 Xray 版本。

## Subscription State

- `subEnable`: `<true|false>`
- `subPath`: `<SUB_PATH>`
- `subClashEnable`: `<true|false>`
- `subJsonEnable`: `<true|false>`
- `subJsonPath` / `subClashPath`: `<SUB_JSON_PATH>` / `<SUB_CLASH_PATH>`
- Subscription URL: `<REDACTED_SUBSCRIPTION_URL>`
- Request format / target: `<uri|json|clash|wireguard>` / `<TARGET_CLIENT>`
- GET status / output node count: `<HTTP_STATUS>` / `<COUNT>`
- Diagnose summary / skipped reasons: `<REDACTED_AGGREGATES>`

订阅服务器独立于面板的 `webBasePath`。URI、JSON、Clash 路径分别由 `subPath`、`subJsonPath`、`subClashPath` 配置，JSON 与 Clash 的路由分别由 `subJsonEnable`、`subClashEnable` 控制；三个入口均注册 GET 与 `/:subid/diagnose`，没有 HEAD 路由。对实际入口执行 GET，并在本地核对内容及诊断；不要仅凭 HTTP 200 判定协议可用，不要把完整订阅响应附入公开报告。

### 变更前后的订阅验收摘要

在同一部署、同一订阅及同一目标客户端上，于变更前后各保存一次成功的 `/diagnose` 原始 JSON 到受保护的本地目录。记录各次 GET 的实际时间和面板版本。每个部署分配一个固定匿名编号，例如 `node-01`。从仓库根目录运行[离线摘要工具](../scripts/subscription_acceptance.py)。文件名、编号、版本和时间在以下命令中均为示例。

```powershell
python scripts/subscription_acceptance.py --after node-01 3.8.1 2026-12-15T02:05:00Z .local/ops/acceptance/after.json

python scripts/subscription_acceptance.py --before node-01 3.8.1 2026-12-15T02:00:00Z .local/ops/acceptance/before.json --after node-01 3.8.1 2026-12-15T02:05:00Z .local/ops/acceptance/after.json
```

每个样本的四个参数依次为节点编号、面板版本、带时区的采样时间、诊断文件。版本未知时填 `unknown`。缺少样本时在文件名位置填 `not-collected`，时间填记录这次缺测的时间。工具将时间统一为 UTC，校验前后顺序、节点编号以及两份诊断中的订阅标识、目标和实际格式。节点编号与版本由采集方核实。原始诊断可能含订阅标识、入站编号、规则和告警文本，归档和分享时使用工具输出的摘要。

| 结果 | 验收含义 |
| --- | --- |
| `ok` / `partial` | 服务端按当前请求的格式生成了节点。后者还有未产生输出的入站，应查看归类的跳过原因。 |
| `empty` / `no_output` | 前者查到零入站，后者有入站但全部跳过。 |
| `estimated` | 历史诊断按匹配的客户端、账号或 WireGuard peer 估算。摘要保留原始计数，不给出验收通过状态。 |
| `not_collected` | 缺少观察值，不能计为零。 |

`nodeCountBasis=generated` 表示诊断复用了当前格式的生成器。`outputNodes` 统计实际生成的 URI 条目、WireGuard 配置、Xray JSON 配置或最终 Clash 代理条目。`skippedNodes` 统计没有生成节点的入站数，一个入站可以生成多个节点。`format_no_output` 表示找到了匹配项，但生成器未输出该入站节点。Clash 的 UDP 计数来自条目中的 `udp` 属性，其他格式按生成节点的协议和 Mixed 的 UDP 设置计数。客户端联网与 UDP 通断需要单独实测。

两次诊断的计数依据均为 `generated` 时，`comparison.delta` 与 `reasonDelta` 取变更后减去变更前。输出数或支持 UDP 的节点数减少、跳过数或不支持 UDP 的节点数增加，记为 `regression`。改善记为 `improvement`，两种方向同时出现记为 `mixed`。仅其他统计或原因改变记为 `changed`，可比较统计相同记为 `unchanged`。一侧缺测、两侧计数依据不同或两侧均为历史估算时标为 `not_comparable`，不输出差值。缺少 UDP 数据时，对应计数与差值为 `null`。未知原因只计入 `other`。

成功生成报告时退出码为 0，包括发现退化的情况；输入无效、采样身份或格式不匹配时为 2。按变更预期解释增减，例如计划内下线节点会减少输出数。诊断基于服务端配置，验收实际业务还应抽检订阅响应与客户端连接。

## Inbound Summary

- tag: `<INBOUND_TAG>`
- protocol: `<PROTOCOL>`
- network: `<NETWORK>`
- security: `<SECURITY>`
- enabled: `<true|false>`
- client count: `<COUNT>`

## Egress Summary

- residential outbound tag: `<OUTBOUND_TAG>`
- country probe: `<COUNTRY_CODE>`
- exit IP: `<REDACTED_EXIT_IP_OR_PUBLIC_ONLY_IF_APPROVED>`
- timing samples: `<CONNECT_TLS_TTFB_TOTAL>`
- Gateway listen / manifest host reachable from its network namespace: `<REDACTED_RESULT>`
- Placeholder outbounds replaced / blocked rule and order verified: `<RESULT>`
- Positive and negative target probes: `<REDACTED_RESULTS>`

Gateway CSV 的 `manual-check` 和国家标签不是健康检测结果；实际出口、来源限制和规则命中需另行验证，保持客户端/中间设备/服务器至少两个视角的证据。

## Traffic Summary

- inbound total: `<BYTES>`
- outbound total: `<BYTES>`
- client total: `<BYTES>`

## Migration And Recovery

- Backup created and recoverable: `<RESULT>`
- Candidate DB integrity / transactional migration: `<RESULT|NOT_RUN>`
- Generated configuration tested with the installed Xray binary: `<RESULT|NOT_RUN>`
- Restart / import failure recovery: `<RESULT|NOT_RUN>`
- Manual conversion needed (TLS trust, removed ciphers, conflicting masks): `<REDACTED_SUMMARY>`

模板保存、Xray 重启和数据库导入包含核心预检，但不替代实际端口与客户端连接测试。仅审查时填 `NOT_RUN`，不为了填写本表而在生产执行迁移、重启或恢复；数据库导入失败恢复结果应在隔离副本验收。

## Findings

- First blocker:
- Risk:
- Recommendation:
- Rollback:
- Not verified / next validation command:
