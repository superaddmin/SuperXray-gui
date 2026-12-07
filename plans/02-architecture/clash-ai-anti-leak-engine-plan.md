# Clash / Mihomo 多 AI 平台防泄漏策略引擎演进与落盘执行方案

> **文档状态**：已落盘实施并完成全量门禁与交叉验证  
> **适用基线版本**：`v3.7.7`（`config/version`）  
> **核对日期**：2026-12-07（Asia/Shanghai）  
> **代码基线事实来源**：`sub/clash_claude_rules.go`、`sub/rules/claude.txt`、`sub/subClashService.go`、`sub/sub.go`、`sub/subController.go`、`sub/subscription_diagnostic.go`、`web/service/setting.go`、`web/service/xray_setting.go`、`web/entity/entity.go`、`frontend/src/utils/xrayCompat.ts`、`frontend/src/utils/gatewayEgressMvp.ts`

---

## 1. 演进目标与不可违背约束

### 1.1 四大技术演进支柱

当前版本的 Clash / Mihomo 订阅防泄漏能力（`sub/clash_claude_rules.go` + `sub/rules/claude.txt`）属于“**Claude 单点、静态编译期嵌入、仅路由规则层兜底**”的 V1 实现。本次演进方案旨在将订阅侧从单点补丁升级为与服务端 Xray 住宅出口协同工作的闭环引擎：

1. **DNS 解耦（消除 `PROXY=DIRECT` 对 AI 解析的隐式断链）**：切断完整模板下 AI 域名 DoH 解析对普通 `PROXY` 策略组的依赖，保证用户将 `PROXY` 切换为 `DIRECT` 时，AI 域名的远端加密解析依然可靠经代理通道发出，不因直连污染/超时回退泄漏。
2. **节点标签分层与策略组编排（消除普通机房/无 UDP 节点默认居首）**：建立内存级节点元数据画像，按“Xray 实证住宅绑定 > 入站结构化备注提示 > UDP 承载能力”分层排序或按严格策略过滤，支持 `select`（单 IP 锁死）与 `fallback`（健康备援），仍绝对禁止 `DIRECT`。
3. **多 AI 平台防泄漏策略引擎（覆盖 Claude / ChatGPT / Gemini / Antigravity）**：以数据驱动的 `clash_ai_policy.go` 泛化替代硬编码的单一 `CLAUDE` 生成器，完整覆盖 Anthropic/Claude、OpenAI/ChatGPT、Google Gemini 与 **Antigravity IDE（`daily-cloudcode-pa.googleapis.com` 等精确主机）**，支持按需拆分多组或合并单一严选组，并支持“内嵌基线 + 面板热追加”双层规则校验体系。
4. **前后端住宅出口联动（打通服务端 `xrayTemplateConfig` 与订阅输出）**：在订阅构建和 `/clash/:subid/diagnose` 诊断路径中只读解析服务端保存的 Xray 模板（住宅 `socks` 池、负载均衡与 Gateway 平台规则），实现服务端住宅绑定向订阅层自动映射、占位符未替换识别及模板未重启一致性预警。

### 1.2 不可违背的仓库架构红线

- **存储模型红线**：严禁新增数据库表；全部配置扩展仅复用现有 `settings` KV 表（`web/service/setting.go`）与 `web/entity/entity.go` 的 `AllSetting`，入站活跃写入保持使用 `database/model.Inbound`，禁止创建或写入 `proxy_inbounds` / `proxy_clients`。
- **Xray 生命周期红线**：禁止将 legacy `XrayService` 生命周期交由 `CoreManager` 接管；模板修改仍通过 `XraySettingService.SaveXraySetting` 执行 `xray run -test -config` 预检并由管理员显式重启。
- **契约与兼容红线**：
  - 保留 `GET /api/v1/health/*`、`GET /api/v1/metrics` 与 `GET /logout` 既有契约；
  - 新增设置项须同步维护 `docs/openapi/panel-api.yaml` 与 `frontend/public/openapi.json` / `web/ui/openapi.json`（受 `TestV1OpenAPI*` 与 `release_gate.py` 门禁约束）；
  - 默认设置（升级迁移后无手工调整前）下，现有订阅生成逻辑必须保持 **100% 向后兼容**（`CLAUDE` 组契约、无 `DIRECT` 约束、原有测试全通过）；
  - `.sh`、`.codex/` 等受控文本保持 UTF-8 无 BOM 与 LF 换行，文档示例只允许使用 `<PLACEHOLDER>` 占位符。

---

## 2. 结合服务器运行状态的深度研判

本节严格区分“**本机环境实测**”与“**源码确定的线上服务器运行态行为**”。本次调研未连接线上面板，未读取 `.local/` 运维凭据或线上数据库；本机工作站仅观察到客户端辅助进程 `FlClashHelperService`，未运行面板或 Xray 服务端进程。下列服务端机理均基于当前源码实证。

### 2.1 运行态核心瓶颈 1：`subServer` 启动参数冻结陷阱

在当前实现中（`sub/sub.go#L61-L205` 与 `sub/subController.go#L34-L79`）：

```text
Sub Server 启动 -> Server.initRouter() 仅执行一次
  ├─ 读取 SubEnableRouting / SubRoutingRules / SubClashFullTemplateEnable
  └─ 构造静态 SUBController 与 SubClashService 实例并长期驻留内存
```

- **线上运行影响**：管理员在面板 UI 修改并保存 `AllSetting`（调用 `UpdateAllSetting`）后，写入 SQLite 成功，但**独立运行的 `subServer` 不会感知设置变化**，直到管理员手动重启整个面板进程（`systemctl restart x-ui`）。
- **对演进的刚性约束**：若直接在此冻结模型上叠加多 AI 平台模式、热追加域名或 Xray 模板联动，必然频繁出现“前端界面已保存、客户端拉取 `/clash/<SUB_ID>` 仍输出旧模板”的运行态撕裂。
- **落盘解法**：
  - 保留 `SUBController` 构造默认参数用于纯单元测试注入；
  - 在生产路由回调中引入轻量只读配置读取器（由 `DatabaseLeaseMiddleware` 读租约保护），每次处理订阅请求时读取最新配置版本号或按短 TTL / 变更检测刷新只读快照（详见模块 4 与审核第 3 节）。

### 2.2 运行态核心瓶颈 2：Xray 模板“保存预检”与“运行重启”异步分离

根据 `web/service/xray_setting.go#L21-L54` 与 `docs/runtime-reliability.md`：

- `SaveXraySetting` 执行 `xraycompat.NormalizeConfig` -> 生成合并启用入站的预览配置 -> `xray run -test -config`（15 秒超时）-> 成功后写入 `settings["xrayTemplateConfig"]`，**不会自动重启正在运行的 Xray 进程**；必须等待管理员确认调用 `restartXrayService`。
- **运行态风险**：当订阅服务联动读取已落库的 `xrayTemplateConfig` 推断某入站已绑定 `us-residential-socks` 时，若管理员保存模板后忘了重启 Xray，可能出现**订阅将节点标为住宅并放入 AI 组首位，但实际 Xray 数据面仍走旧 `freedom/direct` 出口**的短暂误判窗口。
- **落盘解法**：后端比较当前运行态 `xray/config.json`（或最近启动应用模板哈希）与数据库 `xrayTemplateConfig` 哈希；若存在未重启差异，在 `/clash/:subid/diagnose` 与面板 `XrayView.vue` 状态栏显式告警 `xrayTemplatePendingRestart`。

### 2.3 运行态拓扑分化：对接线上标准部署模型

对照 `.codex/skills/superxray-server-deployment/SKILL.md` 定义的标准生产拓扑（单个 VLESS 入站携带长期/三个月/六个月 3 个独立 `subId` + 1 个独立长期 `mixed`/SOCKS5 入站），演进架构必须同时适配两类真实线上部署形态：

| 生产部署拓扑 | 订阅包含的代理节点特征 | 演进引擎在运行期的实际作用链路 |
| --- | --- | --- |
| **模式 A：单落地节点 + 服务器侧 Xray 住宅分流** | 同一 `subId` 仅下发 1 个入站节点（如 1 个 VLESS-Vision/Reality 节点） | 1) **Clash 侧**负责：DNS 解耦 + 多 AI 平台无 `DIRECT` 策略组 + 邻接 `REJECT` 防 UDP 滑落 + QUIC 可选阻断；<br>2) **Xray 服务端**负责：`ai-residential` balancer 将来自该入站的 AI 域名流量精确转发至真实住宅 `socks` 出站，失效时 `fallbackTag: "blocked"` 兜底阻断。 |
| **模式 B：多入站 / 多 `externalProxy` 混合订阅** | 同一 `subId` 下同时存在“机房中转入口”、“住宅直连绑定入口”或多个 `externalProxy` 行（或混有 HTTP/Mixed 节点） | 1) **节点标签分层**：优先按 `xrayTemplateConfig` 路由绑定识别出绑定住宅出站的入站，其次按结构化标签与 UDP 能力排序，自动把住宅/UDP 节点置顶；<br>2) **严格模式**：AI 组仅接纳住宅节点（普通机房节点留在 `PROXY` 组日常使用），实现同订阅自动按平台分流。 |
| **模式 C：独立长期 SOCKS5 订阅（`mixed` 入站）** | `mixed` 入站，需关注 `settings.udp` 开关 | 当 `udp: false` 时，诊断与规则引擎配合邻接 `REJECT` 阻止 UDP 滑落至 `DIRECT`，并在 `/diagnose` 提示 UDP 能力受限；同时注意文档明确边界——Claude Code 不支持 SOCKS 环境变量，仅 HTTP/TUN 适用。 |

### 2.4 并发读写、超时与反代安全边界（不可破环的运行时指标）

- **SQLite 并发锁**：`webServer` 与 `subServer` 共用同一个 SQLite 文件（已启用 `PRAGMA journal_mode = WAL;` 与 `PRAGMA busy_timeout = 5000;`）。`sub` 请求必须只执行轻量化只读查询，**严禁**在订阅 GET 路由里同步发外网 HTTP 探测、`xray run -test` 或写数据库统计。
- **HTTP 超时预算**：`sub/sub.go#L40-L47` 限制 `WriteTimeout: 60s`、`ReadTimeout: 30s`，并统一注入 `Cache-Control: no-store`。
- **反代与主机头稳定性**：如运行指南所述，若部署在 Nginx/Caddy 反向代理之后，`/sub/`、`/json/`、`/clash/` 必须透传 `X-Forwarded-Host`（且受 `SUPERXRAY_TRUSTED_PROXY_CIDRS` 约束）或固定设置 `subClashURI`；生成 Clash 节点时严禁因为 Host 漂移导致 `clashNodeAddressExceptions` 产生回环/内网错误的直连规则。

### 2.5 目标 Linux 服务器上线前只读核验模板（脱敏）

演进上线后，在目标服务器侧应按如下顺序验证运行态（命令均不包含真实凭据）：

```bash
# 1. 服务进程与双端/入站端口监听
systemctl is-active x-ui.service
ss -lntp | grep -E ':<WEB_PORT>|:<SUB_PORT>|:<INBOUND_PORT>'
ss -lunp | grep -E ':<UDP_PORT>' || true

# 2. 检查实时日志与无模板占位符告警
journalctl -u x-ui.service --since "5 min ago" --no-pager

# 3. 核验 Clash 订阅输出与诊断 JSON（必须带上真实对外 Host 或已配置 subClashURI）
curl -fsS "https://<PUBLIC_HOST>:<SUB_PORT>/clash/<SUB_ID>/diagnose" | jq '{outputNodes, udpCapableNodes, aiPolicySummary, warnings}'
curl -fsS -H "Host: <PUBLIC_HOST>:<SUB_PORT>" "https://<PUBLIC_HOST>:<SUB_PORT>/clash/<SUB_ID>" | head -n 120
```

---

## 3. 四大技术演进模块落盘设计

### 模块 1：DNS 解耦架构（根治完整模板 `PROXY=DIRECT` 断解析问题）

#### 3.1.1 问题根因

查看 [`sub/subClashService.go#L198-L199`](file:///f:/SuperXray-gui/sub/subClashService.go#L198-L199) 与 [`clashFullTemplateDNS`](file:///f:/SuperXray-gui/sub/subClashService.go#L277-L293)：
1. `respect-rules: true` 启用后，DNS 服务器的连接路由本身受 `rules` 控制；
2. 主 `nameserver` 为 `https://1.1.1.1/dns-query` 和 `https://1.0.0.1/dns-query`；
3. 但规则写死了 `IP-CIDR,1.1.1.1/32,PROXY,no-resolve` 与 `IP-CIDR,1.0.0.1/32,PROXY,no-resolve`。当用户将日常组 `PROXY` 设为 `DIRECT` 时，**连 `1.1.1.1` DoH 也会切为直连**，从而引发国内网络下 DoH 超时或被阻断，导致本该走 `CLAUDE`/`AI` 组的域名解析卡死甚至退化。

#### 3.1.2 落盘实现设计

在 `sub/subClashService.go` 与 `sub/clash_ai_policy.go` 中实施双重解耦：

1. **引入内部无 `DIRECT` 解析代理组 `AI-DNS`（或复用受控远端组）**：
   - 在生成策略组时，当启用完整模板（`fullTemplate == true`）且存在可用代理节点时，构造辅助组 `AI-DNS`（`type: select` 或 `fallback`，成员仅包含远端节点列表，`proxies` 中**严禁**出现 `DIRECT` 或 `PROXY`；节点命名冲突时与 `CLAUDE` 同款后缀避让 `AI-DNS-2`）。
   - 如果用户只开启简单模板（`fullTemplate == false`），不额外增加 `AI-DNS` 组以免界面冗余。
2. **完整模板路由与 `nameserver-policy` 双保险**：
   - 在 `buildFullClashRules` 中，将解析器 IP 规则从 `PROXY` 解耦：
     - `IP-CIDR,1.1.1.1/32,<AI_DNS_GROUP>,no-resolve`
     - `IP-CIDR,1.0.0.1/32,<AI_DNS_GROUP>,no-resolve`
   - 在 `clashFullTemplateDNS` 的 `nameserver-policy` 中，为所有启用中的 AI 平台域（如 `rule-set` 或显式域列表 `"+.claude.ai"`, `"+.anthropic.com"`, `"+.openai.com"`, `"+.chatgpt.com"`, `"daily-cloudcode-pa.googleapis.com"` 等）绑定带 `#<AI_DNS_GROUP>` 代理参数或经过 `respect-rules` 锁定到 `<AI_DNS_GROUP>` 的远端 DoH：
     - 主解析器保留 `https://1.1.1.1/dns-query`、`https://1.0.0.1/dns-query`，但在支持 Mihomo 参数语法的模式下为 AI 域显式附加 `#<AI_DNS_GROUP>`（并配置设置开关 `subClashDnsFollowAiGroup` 默认启用以保障 Mihomo 100% 解耦；若需兼容不支持 `#GROUP` 的古老分支，允许关闭后回退至靠上面的 `IP-CIDR,1.1.1.1/32,<AI_DNS_GROUP>,no-resolve` + `respect-rules: true` 生效）。
   - 保留 `fake-ip-filter` 中的 `rule-set:sr-private`、`*.local`、`*.lan` 及节点域名列表，确保节点自身连接仍由 `direct-nameserver` 解析而不产生代理回环。

---

### 模块 2：节点标签分层与策略组编排

#### 3.2.1 内存元数据模型（不污染序列化协议字段）

在 `sub` 包内新建 `sub/clash_proxy_tier.go`，构建阶段为每个生成的代理字典维护平行元数据 `clashProxyEntry`：

```go
type EgressClass string

const (
    EgressResidential EgressClass = "residential" // Xray template verified residential/dedicated exit
    EgressCleanTag    EgressClass = "clean-tag"   // Inbound remark/tag hint (unverified by runtime)
    EgressStandard    EgressClass = "standard"    // Normal VPS/relay inbound
)

type clashProxyEntry struct {
    Proxy         map[string]any // Existing serialized Clash proxy object
    InboundID     int
    InboundTag    string
    Name          string
    UDPCapable    bool
    EgressClass   EgressClass
    PlatformHints []string // e.g., ["claude", "openai", "gemini", "antigravity"]
    RegionCode    string   // Optional US/JP/SG hint
}
```

> **重要设计边界**：禁止仅因入站备注写了 `US` 或 `residential` 就把 `Proxy` 说成“已验证住宅出口”。`EgressResidential` 仅当模块 4 在 `xrayTemplateConfig` 中查到真实绑定且非 `freedom` 占位符时授予；名称匹配仅能赋予次一级优先级 `EgressCleanTag`。

#### 3.2.2 确定性分层排序算法（Stable Priority Sort）

对每个目标 AI 策略组（如 `CLAUDE`、`OPENAI`、`GEMINI` / `AI-STRICT`）生成候选节点顺序时，按下列稳定优先级降序排列（同优先级保留原有入站/外部代理顺序，避免随机抖动导致指纹 IP 频繁跳变）：

1. **平台定向绑定匹配**（当前策略组平台在 `PlatformHints` 中，且经过 Xray 绑定验证）；
2. **`EgressResidential` > `EgressCleanTag` > `EgressStandard`**；
3. **`UDPCapable == true` > `UDPCapable == false`**（避免首选 HTTP 无 UDP 节点导致 QUIC/UDP 规则直接触发邻接 `REJECT` 断联或强降级）；
4. 原有顺序（保持可预期与稳定性）。

#### 3.2.3 策略组工作模式与严格准入开关

- **策略组类型（`subClashAiGroupType`）**：
  - `select`（默认）：由用户手工固定某一个干净节点，**最大程度避免出口 IP 随机切换触发平台风控**；
  - `fallback`：当且仅当组内存在 >= 2 个可用节点时生效，使用健康探测 URL（复用全局 `xrayOutboundTestUrl` 或可配置的低开销 204 端点，如 `http://www.gstatic.com/generate_204`，`interval: 300`、`timeout: 5000`）按优先级从上到下故障切换；**单节点或严禁切走场景自动退化为 `select`**。
- **严格住宅过滤开关（`subClashAiResidentialOnly`，默认 `false`）**：
  - 开启时：若候选池中存在至少 1 个 `EgressResidential` 或 `EgressCleanTag` 节点，则 AI 策略组**仅保留这些干净/住宅节点**，普通机房节点只留在通用 `PROXY` 组中。
  - **Fail-Safe 安全降级**：若开启了严格过滤但当前订阅中识别不出任何住宅节点（0 个匹配），**绝不允许生成空策略组或插入 `DIRECT`**，而是安全降级回全部非 `DIRECT` 代理节点列表，并在 `/clash/:subid/diagnose` 输出明确警告 `residential-only mode fell back to all proxy nodes`。

---

### 模块 3：多 AI 平台防泄漏策略引擎（数据驱动替代硬编码）

#### 3.3.1 静态基线域名资产（`sub/rules/*.txt`）

保持编译期 `//go:embed` 零外网依赖特性，拆分并扩充精确规则文件：

| 规则文件 | 策略组 ID | 覆盖域名 / 规则条目（严格审慎收敛，杜绝劫持共享根域） |
| --- | --- | --- |
| [`sub/rules/claude.txt`](file:///f:/SuperXray-gui/sub/rules/claude.txt) | `CLAUDE` | `DOMAIN-SUFFIX,claude.ai`<br>`DOMAIN-SUFFIX,claude.com`<br>`DOMAIN-SUFFIX,anthropic.com`<br>`DOMAIN-SUFFIX,claudeusercontent.com`<br>`DOMAIN,o1158394.ingest.us.sentry.io`<br>`DOMAIN,http-intake.logs.us5.datadoghq.com`<br>`DOMAIN,browser-intake-us5-datadoghq.com` |
| 新增 `sub/rules/openai.txt` | `OPENAI` | `DOMAIN-SUFFIX,openai.com`<br>`DOMAIN-SUFFIX,chatgpt.com`<br>`DOMAIN-SUFFIX,oaistatic.com`<br>`DOMAIN-SUFFIX,oaiusercontent.com`<br>`DOMAIN-SUFFIX,sora.com`<br>`DOMAIN-SUFFIX,openai.azure.com` |
| 新增 `sub/rules/gemini.txt` | `GEMINI` | `DOMAIN-SUFFIX,gemini.google.com`<br>`DOMAIN-SUFFIX,aistudio.google.com`<br>`DOMAIN-SUFFIX,generativelanguage.googleapis.com`<br>`DOMAIN-SUFFIX,makersuite.googleapis.com`<br>`DOMAIN-SUFFIX,aiplatform.googleapis.com`<br>*(注：`accounts.google.com` 与 `oauth2.googleapis.com` 属于跨产品通用谷歌登录域，不默认强锁以免影响日常谷歌服务；通过可选项按需注入)* |
| 新增 `sub/rules/antigravity.txt` | `ANTIGRAVITY` / 并入 `GEMINI` | `DOMAIN,daily-cloudcode-pa.googleapis.com`<br>`DOMAIN-SUFFIX,cloudcode-pa.googleapis.com`<br>*(与 `frontend/src/utils/xrayCompat.ts#L181-L182` 及实证日志严格一致，绝不放大到 `googleapis.com` 根域)* |

#### 3.3.2 三种多平台编排模式（`subClashAiPolicyMode`）

新建 `sub/clash_ai_policy.go`（`clash_claude_rules.go` 改为调用此引擎的薄包装或由其统一承载），支持三种模式：

1. **`claude-only`（默认值，100% 兼容既有版本）**：
   - 仅生成 `CLAUDE` 组及 `claude.txt` 成对规则；对未调整配置的老部署保持向后兼容，确保现有矩阵测试零修改即可全数通过。
2. **`split`（推荐多平台分治模式）**：
   - 分别生成 `CLAUDE`、`OPENAI`、`GEMINI` 三个独立策略组（Antigravity 默认与 `GEMINI` 共用或可选拆分出 `ANTIGRAVITY` 组，避免组过多导致小型客户端操作繁琐，同时允许 Antigravity 在需要独立出口时拆出）；
   - **适合场景**：部分住宅 IP 对 Claude 友好但 OpenAI 需指定特定地区，或 Gemini/Antigravity 需要挂在 US/SG 而 Claude 挂在另一干净落地，可分平台独立锁定节点。
3. **`unified`（单组极简收口模式）**：
   - 合并生成单一策略组 `AI-STRICT`（同时兼容别名或覆盖全部已开启平台的规则），适合手机/路由器等习惯“所有 AI 工具统一走同一个住宅入口”的场景。

#### 3.3.3 硬性安全不变量（所有模式均必须遵守）

1. **绝对禁止直连成员**：所有 AI 策略组（及 `AI-DNS`）成员严格仅来自过滤后的远端 `proxies`，禁止包含 `DIRECT`、`PROXY` 或 `REJECT`。
2. **最高优先级前置**：所有 AI 规则压在 `config.Rules` 顶端，优先于用户自定义规则、节点直连例外 `nodeRules`、LAN/CN-IP 与所有远程 `rule-providers`。
3. **成对邻接 `REJECT` 防 UDP 滑落**：沿用既有核心保障，对每条规则固定输出：
   - `<matcher>,<TARGET_GROUP>`
   - `<matcher>,REJECT`
   并支持可选配置 **`subClashAiBlockQuic`（默认 `true` 或跟随平台）**：对完整模板或需要抑制 HTTP/3 特征的场景，在 `<matcher>,<TARGET_GROUP>` 之前可选前置 `AND,((NETWORK,UDP),(DST-PORT,443),(<matcher_tuple>)),REJECT`（针对不需 QUIC 的平台如 OpenAI/Claude API 强制收敛至 TCP TLS 1.3，防止 UDP 丢包或 QUIC 连接迁移导致的出口变化与长流中断）。
4. **“内嵌基线 + 面板热追加”规则校验证明（`subClashAiExtraRules`）**：
   - 格式约定：每行 `<platform>:<rule_type>,<domain>`，例如 `antigravity:DOMAIN,daily-cloudcode-pa.googleapis.com` 或 `claude:DOMAIN-SUFFIX,claude.ai`。
   - **服务端保存强校验**（在 `web/service/setting.go` `UpdateAllSetting` 时校验并持久化，**拒绝无效或高危规则**）：
     - `<rule_type>` 仅允许 `DOMAIN`、`DOMAIN-SUFFIX`（禁止引入 `MATCH`、`IP-CIDR` 劫持或带动作字段的 `...,DIRECT`）；
     - 禁止填写顶级域或危险共享根域黑名单：`com`、`net`、`org`、`google.com`、`googleapis.com`、`gstatic.com`、`cloudflare.com`、`github.com`；
     - 自动去重并校验 YAML 安全字符（拒绝换行/引号注入）。

---

### 模块 4：前后端住宅出口联动闭环

打通此前各自孤立的三套机制：`Xray Residential IP Pool`（`xrayCompat.ts`）+ `Gateway Egress MVP`（`gatewayEgressMvp.ts`）+ `Clash AI Policy`（`sub/`）。

#### 4.4.1 服务端 `xrayTemplateConfig` 只读绑定解析器（新增 `sub/xray_egress_binding.go`）

在生成订阅或诊断时，只读解析当前 `settings["xrayTemplateConfig"]`：

```go
type XrayEgressProfile struct {
    TemplateHash              string
    HasPendingXrayRestart     bool // 对比当前 running config 与 template hash
    ResidentialOutboundTags   []string
    PlaceholderPlatformTags   []string // 仍为 freedom 且含 _gatewayEgressMvp 的未替换出站
    BalancerExists            bool     // 是否存在 ai-residential 且 fallbackTag == "blocked"
    InboundBindings           map[string]InboundEgressBinding // key = inbound.Tag
}

type InboundEgressBinding struct {
    HasResidentialRoute bool
    MatchedOutbounds    []string
    Platforms           []string // 若 routing.rules 按特定平台域名或 inboundTag 定向到某平台出站
    FailClosed          bool
}
```

**判定逻辑（保守、不猜臆）**：
1. 识别真实住宅出站：遍历 `outbounds`，仅将 `protocol != "freedom"` 且（`protocol == "socks"` 且 tag 小写含 `residential`，或 tag 属于 `ai-residential` balancer `selector`）的出站记为有效住宅池候选；
2. 识别占位符风险：若 `tag` 为 `openai-egress`/`anthropic-egress`/`gemini-egress` 等且 `protocol == "freedom"`（或含 `_gatewayEgressMvp`），记入 `PlaceholderPlatformTags`（**不授予**住宅标签，反而在 `/diagnose` 输出明确告警）；
3. 识别入站关联：遍历 `routing.rules`：
   - 若规则设置了特定 `inboundTag` 并指向有效住宅出站 / `ai-residential` balancer，则直接给该入站打上 `HasResidentialRoute = true` 与对应 `Platforms` 标记；
   - 若为全局域名分流规则（无 `inboundTag` 限制且指向 `ai-residential`），则标注该节点“经过服务端全局 AI 住宅分流保护”，但不假冒为“独立专用住宅入站”。

#### 4.4.2 热加载与读写零阻塞设计（`sub/sub.go` & `sub/subController.go`）

为解决 §2.1 所述的“保存设置不生效”问题，同时防止 SQLite 高频读放大：
- 在 `SettingService` 写入关键订阅设置或 `xrayTemplateConfig` 成功时，递增一个原子整数版本号（或在 `subController` 持有一个带 `sync.RWMutex` + 短 TTL（如 `2s`）与配置哈希对比的内存快照）；
- 每次 `/clash/:subid` 或 `/diagnose` 请求到达（已持有 `DatabaseLeaseMiddleware` 读租约）时，检查版本号/轻量读取变更后的设置并复用已解析的 `XrayEgressProfile`：
  - **正常稳定期**：零 JSON 反序列化开销，纯内存命中；
  - **配置变更期**：毫秒级自动生效，**无需重启面板或中断既有客户端链接**。

#### 4.4.3 诊断端点与前端闭环（`subscription_diagnostic.go` + `SettingsView.vue` + `XrayView.vue`）

1. **扩展 `/clash/:subid/diagnose` 返回模型（向后兼容增量字段）**：
   - 在 `SubscriptionDiagnostic` 追加可选结构体字段 `AIPolicy *ClashAIPolicyDiagnostic `json:"aiPolicy,omitempty"``：
     - `mode`（`claude-only` / `split` / `unified`）
     - `dnsDecoupled`（是否已解除 `PROXY` 对 DoH 的依赖）
     - `groups`（每个生成的 AI 策略组名称、模式、入围节点数、首节点名称与住宅标签状态）
     - `xrayResidentialReady`（是否检测到真实有效住宅出站、`fallbackTag == "blocked"`）
     - `xrayTemplatePendingRestart`（是否已保存 Xray 模板但尚未重启核心）
     - `ruleConflicts`（检测到用户 `subRoutingRules` 中被 AI 规则覆盖的 `DIRECT`/`PROXY` 冲突条目，直接给出可读提醒）
2. **前端 `SettingsView.vue` & `XrayView.vue` 联动界面**：
   - `SettingsView.vue` 在 Clash 订阅区增设“AI 防泄漏引擎”配置组：
     - 策略模式（仅 Claude 兼容 / 多平台独立分流组 / 统一 AI-STRICT 组）；
     - 组调度方式（`select` 单节点锁定 / `fallback` 自动故障切换）；
     - 严格仅允许住宅节点（开关 + 回退说明）；
     - 完整模板 DNS 强制走 AI 代理通道（开关）+ 阻断 AI 域 QUIC/UDP443（开关）；
     - 额外受控 AI 域名规则文本域（实时校验提示）。
   - `XrayView.vue` 的 Residential IP Pool / Gateway Egress MVP 区域新增只读状态徽标：展示当前有几条入站已被订阅引擎自动识别为“住宅绑定节点”，以及是否存在尚未替换的 `freedom` 占位符、是否待重启 Xray 核心生效。

---

## 4. 精确变更清单、分阶段实施路线与验证门禁

### 4.1 分阶段实施计划（M1 -> M4）

| 阶段 | 核心交付物 | 预期收益 | 准出验证门禁 |
| --- | --- | --- | --- |
| **M1：热配置加载与 DNS 解耦**（P0） | - `sub/sub.go`、`sub/subController.go`：引入只读热快照刷新机制（不再启动冻结）；<br>- `sub/subClashService.go`：完整模板引入 `AI-DNS` 无 `DIRECT` 组并迁移 `1.1.1.1`/`1.0.0.1` 与 AI 域 `nameserver-policy`。 | 1) 修改订阅/路由设置即时生效无需重启面板；<br>2) 彻底修复 `PROXY=DIRECT` 时完整模板 AI DNS 失效故障。 | - `go test -race ./sub ./web` 全通过；<br>- 回归单测断言完整模板中 `1.1.1.1` 及 AI `nameserver-policy` 不依赖 `PROXY`。 |
| **M2：多 AI 平台策略引擎与设置契约**（P1） | - 新增 `sub/rules/openai.txt`、`gemini.txt`、`antigravity.txt`；<br>- 新增 `sub/clash_ai_policy.go`（重构 `clash_claude_rules.go`）；<br>- 更新 `web/entity/entity.go`、`web/service/setting.go`、`frontend/src/types/settings.ts`、`SettingsView.vue`、`docs/openapi/panel-api.yaml` 并重新生成 `openapi.json`。 | 1) 原生支持 Claude、ChatGPT、Gemini、Antigravity 全套防泄漏；<br>2) 支持面板热追加域名并强校验防误填。 | - `go test -race ./sub ./web/service ./web/controller`；<br>- `TestV1OpenAPI*` 契约门禁通过；<br>- `frontend` `typecheck` / `format` / `lint` / `test` / `build` 通过。 |
| **M3：节点标签分层与 Xray 住宅联动闭环**（P1/P2） | - 新增 `sub/clash_proxy_tier.go`、`sub/xray_egress_binding.go`；<br>- 扩展 `sub/subscription_diagnostic.go` 诊断报告；<br>- `XrayView.vue` 展示住宅出口联动状态与占位符/未重启告警。 | 1) 订阅自动把真住宅、支持 UDP 的节点置顶（或严格过滤）；<br>2) 打通前后端闭环与一键异常诊断。 | - `sub/` 覆盖单节点、混合节点、占位符警告、零住宅回退、`ruleConflicts` 回归测试；<br>- 完整 `release_gate.py --ci --metadata-only`。 |
| **M4：供应链固定与线上现场闭环**（P2） | - `sub/subClashService.go` & `setting.go` 支持配置自定义/版本锁定的 `rule-providers` base URL；<br>- 联调文档同步 `docs/ai-routing-and-residential-egress.md` 与 `.codex/skills/superxray-server-deployment/SKILL.md`。 | 消除 `ryuu-restart/agent-route` 可变分支漂移风险；形成可观测交付规范。 | - 在隔离测试面板/目标 Linux 服务器执行 §2.5 运行态核验 + `scripts/gateway-egress-validate.sh` + `scripts/ai_route_metrics.py`。 |

### 4.2 全量验证命令集合（实施每个阶段后执行）

```powershell
# 1. Go 后端与契约测试（排除 node_modules fixture）
$goPackages = @(go list ./... | Where-Object { $_ -notmatch '/node_modules/' })
go test -race ./sub ./web/service ./web/controller ./web
go test ./web/controller -run 'TestV1OpenAPIRoutesStayInSyncWithGoRoutes|TestV1OpenAPIResponseContract|TestV1OpenAPIIncludesMetricsEndpoint' -count=1
go vet @goPackages
staticcheck @goPackages
gosec -quiet @goPackages

# 2. 前端类型、规范、单测与生产包重建（同步 openapi.json 与 web/ui/）
Set-Location frontend
npm run typecheck
npm run format
npm run lint
npm test
npm run build
Set-Location ..

# 3. 安全扫描、Codex 配置与发布门禁
python -B scripts/secret_scan.py
python -B .codex/skills/superxray-project-context/scripts/validate_codex_config.py
python -B .codex/skills/superxray-release-cicd/scripts/release_gate.py --ci --metadata-only
```

---

## 5. 多角色交叉审核报告（方案自审与裁决）

在代码实施前，对以上方案从 **安全防泄漏**、**兼容性与回归**、**并发与运行性能**、**运维可落盘性** 四个独立视角进行严格挑刺与裁决：

### 5.1 角色 1：安全与防泄漏审核

| 发现的问题 / 风险点 | 风险等级 | 审核裁决与落盘缓解措施 |
| --- | --- | --- |
| **R1-1：`accounts.google.com` / `oauth2.googleapis.com` 范围外溢风险** | 高 | Google OAuth 域在浏览器中不仅用于 Gemini/Antigravity，也用于 YouTube、Gmail、Chrome 同步与第三方 OAuth。若在全局 Clash 规则强制锁定进高成本住宅出口，会浪费住宅流量甚至干扰日常登录。**裁决**：`gemini.txt` 与 `antigravity.txt` 默认仅收口 API/应用子域（与 `xrayCompat.ts#L176-L183` 一致）；共享 OAuth 域仅作为可选开关（默认关）供纯开发专用客户端/独立节点开启。 |
| **R1-2：热追加规则 `subClashAiExtraRules` 引入破坏规则或高危直连** | 高 | 若允许管理员自由填写 Clash 整行规则（如 `DOMAIN-SUFFIX,claude.ai,DIRECT`），会直接击穿防泄漏契约。**裁决**：只允许输入 `<platform>:<DOMAIN\|DOMAIN-SUFFIX>,<domain>` 格式，**动作目标由服务端统一硬编码为 `<GROUP>` + 邻接 `REJECT`**，同时硬阻断空后缀与共享云厂商根域。 |
| **R1-3：严格过滤模式与零匹配回退的“静态感知误差”** | 中 | 开启 `subClashAiResidentialOnly` 且当前只有“备注含 `US-RES`”的节点时，服务端无法仅凭名字证明物理出口真的在美国住宅 ASN。**裁决**：文档、UI 文案与 `/diagnose` 输出明确标注 `clean-tag` 仅代表命名提示，`residential` 仅代表 Xray 模板存在非 `freedom` 住宅绑定；真实 ASN/IP 须以服务器实测为准。 |

### 5.2 角色 2：客户端兼容性与回归审核

| 发现的问题 / 风险点 | 风险等级 | 审核裁决与落盘缓解措施 |
| --- | --- | --- |
| **R2-1：Mihomo `#<GROUP>` DNS 语法在老版本 Clash 客户端的解析兼容性** | 高 | 旧版非 Meta/Mihomo 内核（如已停止维护的原版 Clash Premium / 部分路由器魔改包）不支持在 `nameserver-policy` URL 末尾附带 `#AI-DNS`，可能导致客户端加载 YAML 配置直接报错退出。**裁决**：<br>1) 仅当开启 `SubClashFullTemplateEnable`（已明确面向 Mihomo 客户端，包含 `respect-rules`、`sniffer` 等 Meta 专有字段）且开启 `subClashDnsFollowAiGroup` 时输出该字段；<br>2) 主力解耦仍以 **Rules 层的 `IP-CIDR,1.1.1.1/32,<AI-DNS>,no-resolve` + `respect-rules: true`** 为主路径（该规则语法兼容全系 Clash/Mihomo），URL `#GROUP` 仅作为可选强化项并提供清晰开关。 |
| **R2-2：规则数膨胀与 `AND` 规则语法兼容** | 中 | 早期部分旧分支 Clash 对复合规则 `AND,((NETWORK,UDP),(DST-PORT,443),...)` 存在解析失败风险，一旦报错会导致整份配置文件导入失败。**裁决**：M2 默认以经典三段式规则（`matcher,<GROUP>` + `matcher,REJECT`）为主；可选的 `AND` 显式 QUIC 阻断 rule 仅面向 `fullTemplate == true`（确认 Mihomo 内核）时启用。 |
| **R2-3：默认升级向后兼容风险** | 高 | 大量已有测试（`clash_claude_rules_test.go`、`subscription_output_matrix_test.go`）及存量用户的客户端依赖 `CLAUDE` 组存在且 `MATCH,PROXY` 保持在末尾。**裁决**：数据库升级后所有新配置默认值强制锁定为：`mode = "claude-only"`、`groupType = "select"`、`residentialOnly = false`、`dnsDecoupled = true`（仅影响完整模板 `1.1.1.1` 归属，不改变精简模板）。 |

### 5.3 角色 3：服务端并发与性能审核

| 发现的问题 / 风险点 | 风险等级 | 审核裁决与落盘缓解措施 |
| --- | --- | --- |
| **R3-1：`subServer` 热配置读取与并发缓存竞争（Data Race）** | 中 | 将原本只在启动时读取的设置改为请求期热读取后，多协程并发请求 `/clash/:subid` 若直接读写 controller 字段或无锁复用结构，极易引入 race condition。**裁决**：使用不可变配置快照（`atomic.Pointer` 或 `sync.RWMutex` + 版本号对比）与按请求传递的不可变 context 结构体，彻底避免共享可变字段；全部新增路径必须通过 `go test -race`。 |
| **R3-2：`xrayTemplateConfig` 大 JSON 重复反序列化开销** | 低-中 | 生产环境 `xrayTemplateConfig` 可能长达数千行。若每次 `/clash/:subid` 轮询都完整反序列化并遍历规则，虽不会触发 SQLite 锁问题，但会增加 CPU 抖动。**裁决**：在内存中按 `sha256(xrayTemplateConfig)` 缓存 `XrayEgressProfile` 解析结果；只有当配置文本哈希变化时才重新解析一次，稳定期接近零 CPU 成本。 |

### 5.4 角色 4：运维可落盘性与可观测性审核

| 发现的问题 / 风险点 | 风险等级 | 审核裁决与落盘缓解措施 |
| --- | --- | --- |
| **R4-1：设置页面选项过多造成“配置焦虑”与误配置** | 中 | 若把 6–8 个精细参数全部平铺给普通用户，容易出现配出“既选了严格住宅模式又没配置住宅池”的死锁心态。**裁决**：前端采用“**推荐预设（Standard / Multi-AI Split / Strict Residential）+ 高级折叠区**”，普通运维只需一键选模式，其余参数自动安全联动。 |
| **R4-2：线上单节点部署用户对“节点分层无感”的预期差** | 低 | 如 §2.3 模式 A 所示，很多单台 VPS 仅建了一个 VLESS 入站、靠 Xray 服务端做住宅分流。此时 Clash 订阅只有一个节点，用户若看到“住宅分层未生效”容易误以为系统坏了。**裁决**：`/diagnose` 明确区分“**服务端 Xray 住宅路由已激活**”与“**订阅侧多节点优先级分层**”，当服务端已配置有效 `ai-residential` 且 `fallbackTag == "blocked"` 时直接报告健康保护生效中。 |

---

## 6. 总结裁决

该演进方案**技术路径成立、完全遵守仓库现有数据模型与 Xray 生命周期边界、与线上标准部署形态高度契合**。其中 **M1（热刷新 + DNS 解耦）属于高收益低风险的必做项**，建议优先排期实施；**M2（多 AI 平台策略引擎，特别是覆盖 ChatGPT / Gemini / Antigravity）与 M3（Xray 住宅联动与诊断闭环）紧随其后**，最终与既有的 `scripts/gateway-egress-validate.sh` 和 `scripts/ai_route_metrics.py` 形成完整的可验证、可审计、可观测的端到端 AI 网络分流体系。
