# WireGuard 服务端入口生产可用性加固方案

- 评审日期为 2026-12-17。第一阶段代码和本机隔离验证已完成，公网及长期运行验收待完成，尚未上线。
- 路线 A 沿用 Xray 原生 `wireguard` 入站、现有 `database/model.Inbound`、整段 JSON 写入和 Xray 生命周期。保持端口互斥，不引入数据库迁移、分配 API 或独立 WireGuard 服务。
- 关联文档：[协议能力补齐计划](protocol-capability-completion-plan.md)、[UI First Phase 6c/6d 交付记录](../04-ui-first-execution/phase-06c-06d-hysteria2-wireguard-stream.md)、[入站创建指南](../../docs/inbound-creation-guide.md)

## 1. 评审依据与适用范围

生产基线取自匿名节点 WG-AUDIT-01。面板为 3.8.1（69ad1b5），与开发基线 83803565f 的相关业务源码一致。HTTPS 健康接口报告数据库就绪、Xray 26.11.9 运行、订阅监听。当前账号可见 VLESS 和 Mixed 各一条，WireGuard 为零。未变更该节点。此前临时实例的配置检查和 UDP 监听属于隔离实验，无法证明公网握手或现网连续性。

[go.mod](../../go.mod) 链接的 API 类型对应 26.10.10，分发和本次隔离集成测试使用 26.11.9。两个构建环节分别检查。下列核心事实以 26.11.9 标签为准。

- [服务端](https://github.com/XTLS/Xray-core/blob/v26.11.9/proxy/wireguard/server.go#L82-L132) 解析 `address` 时取接口主机地址，使用 [CreateNetTUN](https://github.com/XTLS/Xray-core/blob/v26.11.9/proxy/wireguard/netstack.go#L49-L56) 用户态栈。前缀用于面板分配。服务端不使用 `noKernelTun` 切换到内核实现。
- [Peer 账户解析](https://github.com/XTLS/Xray-core/blob/v26.11.9/proxy/wireguard/config.go#L11-L31) 对所有 `allowedIPs` 调用 `netip.ParsePrefix`。本地 26.10.10 预检也复现了裸 IP 失败、公私钥元数据错配仍通过。
- [核心用户接口](https://github.com/XTLS/Xray-core/blob/v26.11.9/proxy/wireguard/server.go#L135-L180) 有 AddUser 和 RemoveUser，连接分发包含用户身份。[调度器](https://github.com/XTLS/Xray-core/blob/v26.11.9/app/dispatcher/default.go#L190-L217) 计数依赖用户标识和策略。面板当前移除 Peer 的 email、私钥和订阅元数据，继续采用整条入站重建。按 Peer 计费、到期、热更新留待后续验证。

## 2. 第一阶段交付

### 2.1 写入和导入

[校验入口](../../web/service/protocol_validation.go) 在创建、单条导入、完整更新时调用 [WireGuard 校验](../../web/service/wireguard_validation.go)。先规范协议名，再验证完整配置。保留未知扩展与整数精度，拒绝非空 `clients`、已知字段错误大小写和不合法的 Peer。错误只含字段路径和规则。

| 字段 | 保存规则 |
| --- | --- |
| secretKey、pubKey | 服务端均必填，使用 Go 标准库 X25519 派生核对 |
| peers | 至少一条，全部停用时允许保留配置 |
| publicKey | 每条必填，与服务器及其他 Peer 公钥不同 |
| privateKey、subId | 填写私钥就要验证公私钥匹配。有订阅 ID 必须有私钥。纯公钥模式两项留空 |
| preSharedKey | 可选，存在时校验。各类密钥接受标准 Base64、Base64URL、64 位 hex，解码为 32 字节，拒绝全零，统一存为标准 Base64 |
| enable、email、keepAlive | 开关缺省启用。非空 email 在单入站内忽略大小写查重。保活间隔为 0 至 65535 的整数 |
| address | 可省略，提供时为 1 至 4 个互不重叠的地址或前缀，保留接口主机位 |
| allowedIPs | 每条 Peer 至少一项。裸 IP 转成 /32 或 /128，首项是客户端主机，有池时须位于池内，附加项可作路由。校验全部前缀重叠，包括已停用 Peer 和同一 Peer 的多项 |

新写入规则不追溯重写已有入站。仅开关入站的 `enableOnly` 不修改旧密钥。完整编辑旧配置可能需要先修复字段。数据库恢复在[候选库](../../web/service/database_import.go)中按批次只读审计，日志仅写入站 ID 和规则告警，原有数据库与核心预检继续生效。整库恢复与单条导入的规则不同。

### 2.2 地址分配和订阅

`settings` 新增可选字段：

```json
{
  "mtu": 1420,
  "secretKey": "<base64 32B>",
  "pubKey": "<base64 32B>",
  "address": ["10.66.66.1/24"],
  "peers": [
    { "email": "wg-a", "publicKey": "...", "privateKey": "...", "allowedIPs": ["10.66.66.2/32"] }
  ]
}
```

[前端分配器](../../frontend/src/utils/inboundCompat.ts) 只在新建时默认使用 `10.66.66.1/24`。缺少网段的旧入站要求手工维护。IPv4 优先，从接口地址加一开始，走到末端后从网段开头继续，跳过服务器、保留地址、停用 Peer 和所有附加前缀。按区间跳过已占段，避免遍历 IPv6 空间。IPv4 /31 及更小的池、IPv6 /127 及更小的池不自动分配。无可用地址时允许人工调整。禁用保留地址，删除释放地址。

后端校验前端或 API 提交的实际地址，不重新分配。写入携带最新 `revision`，若遇 HTTP 409 应重新读取并合并，避免并发覆盖。同一网段可能与用户现有网络冲突，部署前应核对。

[订阅实现](../../sub/wireguard_subscription.go) 仍使用首个可解析地址。普通订阅可能拼接多个结果，默认 Base64，原生客户端应使用独立的单 Peer 配置并按设置解码。Xray JSON、Mihomo YAML、原生配置分开验收。当前输出单地址、原生 IPv4 DNS 和双族默认路由，不承诺完整 IPv6 或双栈交付。

### 2.3 保存、恢复与交互

1. [运行时预检](../../web/service/wireguard_runtime.go) 只对将要生效的 WireGuard 监听执行。使用实际投递的过滤结果，依次检查面板链接的 gRPC 类型和已安装 Xray 的单入站候选配置。预检在数据库提交和删除旧监听之前完成。它不占用真实端口，也不代表完整模板或端到端业务校验成功。
2. [入站服务](../../web/service/inbound.go) 提交后按旧、新生效状态执行删除和添加。最后一位 Peer 停用时省略监听，重新启用第一位时不重复删除。记录入站 ID、有效 Peer 数、耗时和待重启状态。恢复沿用已确认的监听和最新已提交的授权，禁止用旧配置恢复已撤销的 Peer。
3. [入站页](../../frontend/src/views/InboundsView.vue) 和[客户端总览](../../frontend/src/views/ClientsView.vue) 提示重建影响，取消后不提交。运行中的整段编辑即使只改备注或 MTU 也可能断线。换密钥、PSK 或地址需要同步更新客户端。其他 Peer 应保留原配置，恢复时间由实测确定。
4. [入站控制器](../../web/controller/inbound.go) 在成功响应头 `X-Xray-Sync` 返回 `synced` 或 `pending`。前者表示本次无需安排重启，含无有效监听的情形。后者表示写入已提交但同步未完成。保留 JSON 响应契约，详见 [API](../../docs/api.md#61-inbound-crud)。
5. [状态服务](../../web/service/server.go) 的 `xrayRestartPending` 汇总模板和全局待处理标志。状态缓存约两秒更新，自动任务约每 30 秒尝试恢复，手动停机时保留请求。标志可在重启前被消费，失败后重新置位。重启可能影响同一核心的其他协议，须以实际业务复测和健康检查确认恢复。

## 3. 端口共存与后续专项

首版保留 [PortExists](../../database/repository.go) 规则。禁用记录仍占位。同地址同端口生成相同 Tag，[数据库](../../database/model/model.go#L82) 与 [Xray](https://github.com/XTLS/Xray-core/blob/v26.11.9/app/proxyman/inbound/inbound.go#L38-L49) 均要求唯一。26.10.10 单独预检已复现重复 Tag 失败、独立 Tag 通过。

以后若开放共端口，必须统一新增、编辑、导入的稳定标识，保留存量路由、流量统计和恢复引用，纳入模板监听。传输判定应核对目标版本的 mkcp、XHTTP 仅 h3、Hysteria、Tunnel 和 Shadowsocks 等实际组合，未知组合保守拒绝。传统 quic transport 已移除。两个创建顺序、重启、单独删除、恢复、回退后继续编辑都需要验证。旧版回退前应先拆分共端口记录并更新客户端。

后续分别验证原生动态用户管理、计量、吞吐和多用户负载，再决定是否需要独立服务。暂不引入内核 WireGuard、额外协议变体或新的生命周期入口。

## 4. 验证与发布条件

### 4.1 本机隔离验证

在 PowerShell 中将 `SUPERXRAY_TEST_XRAY_BINARY` 指向已核对 SHA-256 的核心绝对路径。未设置时真实核心用例会跳过。项目测试入口见 [AGENTS.md](../../AGENTS.md)。

```powershell
python "$env:USERPROFILE\.codex\scripts\go-serial.py" go test -count=1 ./database/... ./sub/... ./web/... ./xray/... ./util/...
python "$env:USERPROFILE\.codex\scripts\go-serial.py" go vet ./database/... ./sub/... ./web/... ./xray/... ./util/...
Push-Location frontend
npm run typecheck
npm run lint
npm run format
npm test
python "$env:USERPROFILE\.codex\scripts\go-serial.py" npm.cmd run build
Pop-Location
python scripts/secret_scan.py
```

- [校验测试](../../web/service/wireguard_validation_test.go)、[运行时测试](../../web/service/wireguard_runtime_test.go)与[同步响应测试](../../web/controller/inbound_sync_test.go)覆盖错误写入、保留旧记录、启停和操作结果。
- [并发回环测试](../../sub/wireguard_real_core_test.go) 使用出站生成器与手工构造的服务端配置，验证三个 Peer 的 TCP、UDP 双向回显。
- [生命周期测试](../../sub/wireguard_lifecycle_test.go) 启动临时库、订阅服务和独立核心，从 HTTP 获取 JSON 出站。覆盖热添加、停用最后一位 Peer、到期、密钥轮换、手动停机保存、恢复后通信及删除 RPC 失败。普通和 Clash 订阅验证响应内容，客户端通信需另测。
- 在隔离 Linux 测试目录中设置 `SUPERXRAY_TEST_XRAY_BINARY` 为目标核心绝对路径，运行 `go test -count=3 -run '^TestRealXray' ./web/service ./sub`。持续观察可用 `SUPERXRAY_TEST_WG_DURATION=24h go test -v -count=1 -timeout=25h -run '^TestRealXrayWireGuardLifecycle$' ./sub`，每约两秒各发起一次 TCP、UDP 回显，每 30 轮记录进度。观察期内须保持主机运行。
- [Linux 客户端测试](../../sub/wireguard_clients_linux_test.go) 还需将 `SUPERXRAY_TEST_WG_BINARY`、`SUPERXRAY_TEST_MIHOMO_BINARY` 分别指向 `wg` 和 Mihomo 可执行文件的绝对路径。使用支持 WireGuard、用户和网络命名空间的 Linux，安装 `ip` 和 `unshare`。以普通用户运行 `go test -v -count=3 -run '^TestRealXrayWireGuardLinuxClients$' ./sub`。三个客户端各用独立密钥和地址，测试只在新命名空间创建临时接口和回显路由。检查输出确有三种客户端通过记录，缺少参数会跳过。
- 仅在独立测试库和回环面板配置 `SUPERXRAY_E2E_*` 与 `SUPERXRAY_E2E_MUTATION=1`。运行 `npm run e2e -- --grep "WireGuard|protocol matrix|inbounds, clients, and peers|Phase 6 protocol"`。需要验证停机后保存及恢复时另设 `SUPERXRAY_E2E_RESTART=1`，该测试会停止并重新启动目标核心。

2026-12-20 复核覆盖前端 190 项单测及 Chromium 7 项用例，包含同名 VLESS 与 WireGuard 的活动隔离、首个 Peer 地址回收、备注保存、扩展大整数、纯公钥、丢失写响应和停机恢复。

Ubuntu 24.04（WSL 2）实测使用 Xray 26.11.9、内核 WireGuard、wireguard-tools 1.0.20210914 和 Mihomo 1.19.35。三种客户端在首次保存、轮换密钥并重新启用、手动停机保存再恢复三个阶段完成 IPv4 TCP 和 UDP 回显，最终连续三轮通过。Mihomo 仅加载订阅中的代理，使用测试路由指向回显服务，先做限时就绪探测，再用新连接验证。原生测试仅配置回显路由，未更改系统 DNS。持续观察另用独立的 Xray 客户端和服务端，开始时间为北京时间 2026-12-20 19:27，尚待最终结果。

Linux 首轮冷启动时出现一次新增监听端口冲突未被及时识别的情况，随后连续三轮通过。进程的 500 毫秒存活观察有边界，发布前应在目标节点负载下复查冲突恢复及业务连通性。

### 4.2 生产准入前仍需完成

- [ ] 在隔离 Linux 节点放行独立 UDP 端口。验证原生 WireGuard、Mihomo、Xray 的独立配置、外部握手、出口、DNS 与 TCP/UDP 实际通信，分开记录 IPv4 和 IPv6 结果。
- [ ] 核验轮换密钥、撤销和轮换后的新配置。记录其他 Peer 及同核 VLESS、Mixed 的中断时间和恢复，验证限时失败、手动停机和恢复失败的提示。故障注入只在隔离环境进行。
- [ ] 建议完成至少 24 小时观察，记录重连、资源消耗、丢包、吞吐及重启次数。持续观察不能由短时回环替代。
- [ ] 按[在役升级手册](../../docs/systemd-upgrade.md)落实外部基线、服务器本地切换作业、独立回滚定时器和[外部业务验收](../../docs/operations-readiness.md#升级期间的外部验收)。缺项保持旧服务。回退演练须确认当前库可读、可编辑，保留新增写入和撤销记录。

## 5. 评审决议

| 决策 | 结论 |
| --- | --- |
| D1、D4、D6 | 新建默认 10.66.66.1/24，使用地址数组，前端预填加后端校验，不新增 API |
| D2、D3 | 区分纯公钥和托管订阅，非空 email 单入站唯一 |
| D5 | 同端口共存推迟至独立专项 |
| D7 | 成功响应头报告本次结果，状态字段补充全局提示 |
| D8、D9 | 新写入校验两端密钥对且统一编码，旧库审计不改写 |
| D10 | 两处入口共同提示断线风险 |

**结论**　首版保留路线 A。代码与本机验证完成，生产发布仍须通过第 4.2 节。
