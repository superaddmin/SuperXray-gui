# CHANGELOG

本项目遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 与语义化版本号。

## [Unreleased]

## [3.9.0] - 2026-12-21

### Added

- WireGuard 入站支持配置接口网段、预填并回收 Peer 地址、管理仅公钥 Peer，以及按入站检查密钥、地址和订阅 ID。保留未设置网段的历史配置。
- 入站写入返回 `X-Xray-Sync`，面板提示已保存但待同步的操作。写请求丢失响应后回读入站版本和核心状态，不自动重试。
- 增加 Linux 隔离环境的原生 WireGuard、Mihomo 和 Xray 客户端回归，覆盖订阅通信、轮换、停机恢复和真实 RPC 故障。

### Fixed

- 跳过已确认没有监听的 WireGuard 到期记录，避免重复重启整核。手动启动和后台恢复共用状态检查，保留启动过程中到达的新请求。
- WireGuard 按公钥操作 Peer，隔离同名普通客户端的活动记录。修复备注保存、扩展大整数精度、无地址池沿用旧预填值以及缺少私钥仍可分享等问题。
- 活动 WireGuard 配置保存前使用本机核心预检，停用配置仍校验字段类型。停用最后一位 Peer 时关闭该监听。

### Upgrade

- 在役升级前备份数据库并验证副本迁移。旧配置不会自动补写网段或订阅 ID。修改运行中的 Peer 可能短暂中断该入站的会话，保存后请核对订阅和实际通信。

### Documentation

- 更新 systemd 在役升级手册和部署技能，明确停服前的独立回滚定时器、服务器本地作业、外部监控和断线恢复流程。

## [3.8.1] - 2026-12-15

### Security

- 使用 Go 1.27.5 和 golang.org/x/net v0.64.0 修复 IDNA 处理可能造成过高 CPU 消耗的问题（GO-2026-7051）。同步更新前端开发依赖锁文件。

### Added

- 新增依赖就绪探针，分别报告数据库、Xray 和订阅监听状态，并提供外部监测规则、维护静默及恢复验收示例。
- Xray 管理页区分未保存、已保存待应用和已应用，跨页检测更新时保留本地草稿。
- 新增离线订阅验收摘要，可比较同一节点及订阅变更前后的输出数量与跳过原因。

### Fixed

- 批量设置提交后统一刷新订阅缓存。订阅读取同一数据库快照，临时失败后可以重试，数据库被替换后重新加载。
- 设置页按生效时机区分完整 Clash 模板、监听地址及路由前缀。
- 修复订阅 TLS 配置无效时回退到明文的问题。订阅启动失败会关闭该监听并保留管理面板，供管理员修复配置。
- 订阅诊断按目标格式的实际渲染结果计数，多出口、格式不支持和多行 WireGuard 配置均使用交付格式的计数单位。
- 路由规则编辑器在按 Tab 或确认时保留刚输入的自定义入站标签。
- 导入前检查面板数据库结构，拒绝无关的 SQLite 文件。分批处理大型数据库迁移和流量写入，清理超额客户时保留其他客户及其精确数值。
- 入站、客户端和 Xray 模板编辑增加版本冲突检测。启停操作只更新开关，配置预览保留在线状态，配额与改名同步更新。
- 统一热更新与重启的客户端筛选，启动失败后按已提交的客户状态恢复旧模板，并限制核心校验输出占用。
- 隔离各订阅的客户端字段，修复特殊字符的 YAML 输出、订阅路径冲突和部分无效配置处理。
- 修复 LDAP 同步切换目标后的基线、客户端 IP 记录重复统计及日志归档失败时的源文件保护。

## [3.7.8] - 2026-12-08

### Added

- Clash/Mihomo 订阅可为 Claude、OpenAI、Gemini 和 Antigravity 分别设置代理组，也可共用一组。默认沿用仅为 Claude 分组的策略。完整模板支持专用 DNS 和可选的 QUIC 阻断，订阅诊断可查看分组成员、住宅出口和待重启的 Xray 模板。
- Claude 分组新增 `clau.de`、两个 MCP 域名以及三个专用认证和 CDN 主机。升级时，已配置的相同自定义规则只生成一次。
- Linux amd64 和 arm64 发布包随附 `SHA256SUMS`，可在安装前校验下载文件。

### Fixed

- 修复 IPv6 分享链接和 TLS、Reality 传输参数的导出，修正客户端流量累计、周期重置和 LDAP 配额换算。
- Xray 模板和出站测速地址现在一起校验和保存。任一项无效或写入失败时保留原配置。
- 修改面板账号后，当前页面会自动使用新的 CSRF 令牌，后续操作无需手动刷新。
- 从面板和订阅的默认 Xray 模板移除已弃用的 Freedom `noises` 字段，避免新建配置产生弃用告警。

### Security

- 面板加密会话 Cookie，并移除其中的密码摘要。升级后请重新登录面板。

## [3.7.7] - 2026-11-24

### Added

- 新增 AI 分流测量工具，可从脱敏 CSV 汇总请求成功率、流式中断率，以及连接、首字节和首次输出的 P95 延迟。

### Changed

- 更新登录页布局和品牌图标，登录标题随中英文选择切换。
- 更新 README 的七组面板截图，使用演示数据展示入站、客户端、Xray 出站工具和 Telegram 配置等实际界面。

### Fixed

- 修复重复应用 AI 住宅分流时通用规则抢先匹配网关专用流量的问题。保留自定义负载均衡策略和回退出口，未配置回退时使用阻断出口。
- 补齐 Claude 内容服务和 Gemini 相关域名的分流规则。

### Security

- 更新 Gorilla WebSocket 依赖，修复客户端生成帧掩码时使用弱随机数的问题（[GO-2026-6278](https://pkg.go.dev/vuln/GO-2026-6278)）。

## [3.7.6] - 2026-11-21

### Changed

- 客户端列表在桌面按入站、流量和状态分列，在窄屏以卡片展示。详情和启停按钮随长邮箱换行，详情弹窗遮罩凭据与订阅 ID。
- 入站详情按用途分组客户端管理按钮。新增、编辑、复制和查看 IP 等弹窗支持按 Esc 关闭，并将键盘焦点还给原按钮。

### Fixed

- 在线状态请求失败或响应格式异常时显示“未知”。客户端列表刷新失败时保留可查看的数据，成功刷新后再开放启停操作。
- 面板二进制包含 Vite 生成的下划线前缀脚本，修复客户端和入站页面因缺少共享脚本而无法加载的问题。

## [3.7.5] - 2026-11-21

### Changed

- Linux 安装包和 Docker 镜像的默认 Xray 核心升级至 `v26.11.9`。面板在生成运行配置时转换 Freedom 延迟字段，支持回退到 `v26.10.21`。
- 路由规则可从面板入站、当前模板入站和 DNS 标签中选取 `inboundTag`，也可手填或粘贴多个标签。日志设置兼容 `loglevel` 和 `logLevel`。

### Fixed

- 单个、批量和定时流量重置只恢复因配额停用且尚未过期的入站。面板重置只操作当前用户的入站计数，保留其余配置。
- 重装和升级保留已有短面板路径。脚本在设置读取失败时中止。VLESS 新增、编辑、导入会先验证非空回落规则，并清除空回落数组。
- 安装器在停服前检查下载包，切换失败时恢复旧版本。端口、凭据和面板路径在同一事务内更新。Alpine 支持通过管理命令重载服务。
- 修复实时状态在慢连接或断开时卡住的问题。Xray 日志筛选会显示最后一次搜索的结果，并修正 AdGuard 家庭保护 DNS 预设和 WARP 配置导入。

### Security

- 登录按可信来源 IP 和用户名限制并发验证与失败次数。登录和设置共用 TOTP 密钥规范化与校验。
- LDAP 自动删除先建立可信基线，遇到空目录或显著收缩时暂停删除。LDAP 请求增加超时，避免目录服务无响应时长期占用登录与同步任务。
- WebSocket 按请求协议、主机和有效端口核对浏览器来源，支持可信代理和 IPv6。网关校验脚本会正确报告缺少访问范围和配置解析失败。

## [3.7.4] - 2026-11-15

### Added

- Clash/Mihomo 精简与完整模板内置 Claude 代理规则：`claude.ai`、`claude.com`、`anthropic.com`、`claudeusercontent.com` 及其子域，以及三个已确认的 Desktop/Code 遥测主机，优先路由到独立的 `CLAUDE` 选择组；每条代理规则后紧跟同域名 `REJECT`，避免节点不支持 UDP 时回落到后续直连规则。规则源 `sub/rules/claude.txt` 编译期嵌入，不依赖完整模板、自定义路由开关或远程规则集。

### Changed

- 将 Clash 配置组装抽取为 `buildClashConfig`，精简与完整模板共用同一代理组和规则入口；补充规则顺序、组名冲突与真实订阅输出回归测试。
- 更新部署指南与 API 文档，说明 Claude 规则的分组、优先级、UDP 拒绝语义和客户端验收步骤；新增 Claude 订阅来源隐私审计与本机 Claude Desktop 网络信息审计。

## [3.7.3] - 2026-11-15

### Security

- 新数据库不再创建固定默认管理员；一键安装器继续初始化账号，直接运行二进制或 Docker 时须先通过本地 `setting` CLI 设置用户名和密码。已有账号保持不变，日志不输出初始凭据，详见 `docs/upstream-v3.7.3-bootstrap.md`。
- WireGuard 客户端配置逐行拒绝控制字符，避免备注、地址或密钥注入额外配置指令；所有订阅格式、诊断及错误响应统一发送 `Cache-Control: no-store`。
- Xray JSON 订阅与 Vue 分享链接移除仅服务端使用的 finalmask 源 IP `filter`，保留数据库中的原配置及其他扩展字段。

### Fixed

- 修复配额耗尽入站的周期重置：记录内部 `QuotaDisabled` 原因，仅恢复被配额自动关闭且未过期的入站；手动关闭和历史无原因标记的关闭状态保持不变。周期重置成功后同步运行核心，尊重手动停机。
- 定时任务兼容标准五字段及带秒的六字段 cron 表达式，保留配置时区、`CRON_TZ` 和描述符语义。
- Web/Sub 关闭使用独立的 5 秒退出上下文，忽略已关闭监听器及未运行核心的预期状态，避免重复关闭的误报。
- 公网 IPv4/IPv6 查询改为异步刷新：成功缓存 5 分钟，任一地址族失败后 1 分钟重试并保留最后成功地址，避免状态请求被外网查询阻塞。
- TLS 分享链接和 JSON 订阅保留 `cipherSuites`；自定义密码套件且未显式指定指纹时使用 `unsafe`，逐个隔离 `externalProxy` 覆盖，明文链接不携带 TLS 参数。
- Shadowsocks 的 TCP HTTP 根路径伪装可导出为 Mihomo `obfs` 插件；不兼容路径和其他协议继续拒绝该映射。

### Changed

- 选择性吸收 `MHSanaei/3x-ui v3.11.0` 与 `alireza0/x-ui v1.15.0`，对两个固定稳定版区间的 130 条提交逐项记录已有覆盖、实际适配和暂缓原因，详见 `docs/upstream-v3.7.3-integration.md` 及两份 TSV。
- 补齐 XDRIVE 的 VLESS、encryption、flow、testpre 与 mux 约束及服务名归一；校验 Lua DNS/路由互斥字段；原子转换旧 KCP finalmask 为 `mkcp-legacy`，冲突或空加密口令明确报错。XDRIVE 的完整专用向导、MASQUE、节点/Host 模型及 Telegram 整包重构仍未采用。
- 保留 Vue UI、SQLite 入站 JSON 活跃模型、CoreManager 生命周期边界、Xray v26.10.21 运行时及 Linux amd64/arm64 发布策略；API 类型依赖仍按既有 v26.10.10 基线锁定。
- 根据发布漏洞门禁将 Go 工具链更新到 `1.27.4`，brotli 更新到 `1.2.7`、compress 更新到 `1.20.2`，修复可达的 Go 安全告警。
- 将 Vite 从 `8.2.1` 更新到 `8.2.6`、间接依赖 follow-redirects 从 `1.16.0` 更新到 `1.16.3`，修复本轮 npm 高危告警。生产依赖审核为 0 漏洞；全量审核仍有 8 项来自 typescript-eslint/minimatch 开发工具链的中危告警，未强制跨主版本升级。

## [3.7.2] - 2026-11-02

### Changed

- 优化客户端总览页面的筛选、结果反馈、响应式布局和无障碍操作体验。
- 统一客户端页面的中英文提示，并重新生成嵌入式前端发布资源。

### Chore

- 排除本地截图和证书目录，避免运行环境文件误上传到 GitHub。

## [3.7.1] - 2026-11-02

### Added

- 客户端总览新增启动与停止操作，可直接控制普通协议客户端及 WireGuard peer 的运行状态。
- 启停操作增加全局互斥、失败恢复、刷新禁用和无障碍标签，并补充源码回归测试与 Playwright 用例。

## [3.7.0] - 2026-11-01

### Added

- 新增可选的 Clash 完整模板开关 `subClashFullTemplateEnable`：开启后 `/clash/` 输出 DNS、sniffer、5 个 AgentRoute 远程规则集和完整规则顺序，并自动生成节点服务器直连例外；默认关闭，保持原最小输出，切换后需重启面板。
- 完整模板增加 `DST-PORT,3478/5349/19302,PROXY`，让 STUN/TURN 端口在 TUN/增强模式下优先走代理。
- 订阅诊断新增 `udpCapableNodes` / `udpUnsupportedNodes`，并在存在不支持 UDP 的节点时追加警告。

### Changed

- 订阅交付技能、部署文档和 `render_subscription_delivery.py` 在交付末尾附公开的终端侧 DNS/WebRTC 自查链接（第三方指南，不表示已验收）。

### Fixed

- 日志轮转将切片索引提取为显式变量并标注 gosec 误报，保持原有清理逻辑。

## [3.6.0] - 2026-10-23

### Added

- 新增受登录保护的 `GET /panel/api/server/checkUpdate`，对比当前面板版本与 GitHub 最新稳定 Release；控制器缓存 10 分钟，Dashboard 和顶部状态栏显示可更新版本与 Release 链接，不自动下载或安装。

## [3.5.0] - 2026-10-22

### Added

- 选择性集成 `MHSanaei/3x-ui v3.10.2` 的 Xray v26.10.10 配置兼容层：旧 XHTTP/XDNS/UDP Hop/WireGuard/DNS 字段可幂等转换，无法安全转换的配置会在写入前明确拒绝。运行时发行包固定为现有 `v26.10.21`。
- 增加固定共同基线、本地 131 条与上游 973 条提交来源清单、双侧文件差异与处理矩阵，区分实际适配、保留本地和未采用范围，详见 `docs/upstream-3x-ui-v3.10.2-integration.md`。
- 选择性集成 `alireza0/x-ui v1.11.4`：新增受登录与 CSRF 保护的 ECDSA P-256 自签名证书生成接口，以及 Vue TLS 内联证书/私钥填写能力。
- 补齐 Hysteria QUIC、TUN、XHTTP 扩展与 XMUX 结构化配置，兼容旧字段并保留未知 JSON 扩展。

### Changed

- 升级 Go 工具链至 1.27.2，配置兼容基线为 Xray v26.10.10，运行时发行包固定为 v26.10.21；同步发布脚本与 Docker 运行时，保留 SuperXray 的 Vue UI、旧 API、SQLite 入站 JSON 模型、CoreManager 生命周期边界和 Linux amd64/arm64 产物策略。
- 核心版本选择与安装限定为 `v26.10.10` 及以上稳定版本，默认下载 `v26.10.21`；替换前校验发布归档摘要及完整候选配置，配置写入原子化，升级/启动失败进入原配置与原核心恢复路径。
- SQLite 导入先在隔离候选中迁移并生成完整 Xray 配置预检；使用维护租约协调活动访问，失败保留原库，不引入上游 PostgreSQL 或规范化 clients/hosts 模型。
- 将启动、CLI 与导入的历史迁移纳入同一事务；保留旧入站 tag、现有 externalProxy、未知 JSON 字段和大整数，四条入站写路径在保存或提交失败时完整回滚。
- 适配上游通用修复：Telegram 自助回调校验用户归属并保护管理员向导、订阅/日志缺字段容错、cron panic 恢复和手动停机保护；Vue 编辑备注时保持原始配额字节数。
- 将本项目 Vue 依赖更新到 `3.5.44`、Axios 更新到 `1.20.0` 并同步受影响的安全补丁锁文件；保留既有 Vue/Vite 工具链。
- 同步 `alireza0/x-ui v1.11.4` 的 Go 依赖基线；保留 SuperXray `3.4.3` 版本体系、Vue UI、WARP Matrix、订阅、Gateway Egress、CoreManager 隔离和 `database/model.Inbound` 活跃写模型。
- 将前端 `axios` 与 `vite` 提升到已修复版本，并更新受影响的间接依赖锁定，消除本轮审核发现的高危 npm advisories。
- 为 TUN、Hysteria QUIC、XHTTP/XMUX 与自签名证书界面补齐中英文映射和回归测试。

### Fixed

- 修复旧 XHTTP session、Reality 别名、UDP Hop 与 xDNS 配置在目标核心下的兼容性，并保留入站 tag、未知扩展和已存在的 AES-GCM/XChaCha Shadowsocks 方法；Reality 与非空 TCP finalmask 明确拒绝。
- 修复 JSON 订阅的 TLS pin 类型、Vision mux 与 loopback 监听语义，安全引用 Clash 标量，并防止 LDAP 空目录触发全部客户端删除。
- 区分面板出站代理的 `SOCKS5` 本地 DNS 与 `SOCKS5H` 代理端 DNS 语义，并在 Vue 设置页提供明确的代理类型选择。

### Security

- 修改已启用的 TOTP 认证器或禁用二次认证时要求当前旧验证码；首次启用验证新认证器，校验失败不部分保存设置。
- 新增 `SUPERXRAY_TRUSTED_PROXY_CIDRS` 可信代理边界，统一订阅地址、HTTPS 判断、限流与审计身份；默认只信任 loopback，显式空值关闭代理信任，容器/远程反向代理需配置实际来源 CIDR。

## [3.4.3] - 2026-07-14

### Security

- 升级 Go 与 Docker 构建工具链至 1.26.5，修复标准库 `crypto/tls` 与 `os.Root` 的可达安全漏洞。
- 强化仓库秘密扫描，覆盖通用及加密 PKCS#8 私钥、PEM/KEY/PK8 文件、JKS/PKCS#12/PFX 等二进制密钥容器，并取消对已跟踪 `web/ui` 文件的扫描豁免。
- 扩展本地证书、私钥和密钥容器忽略规则，降低敏感材料误提交风险。
- 补充秘密扫描回归测试，覆盖未跟踪、已忽略、强制跟踪、二进制密钥材料和生成前端资源等边界。

### Changed

- 同步贡献指南、Agent 指令、中文 README 与前端 README 到当前 Go 1.26.5、Vue 3.5、Vite 8、TypeScript 6 架构及实际验证流程。
- 修正文档中的 HTTP/Mixed 订阅能力、失效的历史计划引用、当前目录结构、前端事实源和嵌入式构建说明。

### Fixed

- 修复 CodeQL `push` 仅配置 tag 过滤器导致 `main` 分支提交不触发扫描的问题，并为发布门禁补充回归检查。

### Removed

- 清理已经完成或失效的历史实施计划，保留当前工作区治理与文档事实同步计划。

## [3.4.2] - 2026-06-26

### Fixed

- 修复日志后端重初始化、关闭与 Xray 进程 finalizer 警告日志并发执行时可能触发的数据竞争，补充 `go test -race` 回归覆盖。

## [3.4.1] - 2026-06-26

### Changed

- 同步发布元数据、README、部署/API/架构文档与 OpenAPI 生成物到 `v3.4.1`。
- 发布门禁允许 `docs/superpowers/**` 历史计划、规格和报告保留当时版本号，避免 patch release 误改历史证据。

### Removed

- 从 Git 索引移除误提交的 `build/x-ui` 构建产物，并忽略本地 `build/` 输出目录。
- 删除未引用的历史 Windows 说明文件和旧截图/教程图片，保留当前 README 实际使用的 UI 截图、品牌图与捐赠按钮资源。

## [3.4.0] - 2026-06-25

### Added

- 为 HTTP 与 Mixed 入站新增代理账号订阅导出能力：支持按账号或顶层 `subId` 匹配订阅，统一补齐前端分享链接、URI 订阅、Xray JSON 与 Clash/Mihomo 输出。

### Security

- 选择性同步上游 `MHSanaei/3x-ui v3.3.1` 的 Xray 日志路径安全修复：运行时生成配置时将 `log.access` / `log.error` 限定到面板日志目录下的同名文件，保留 `none` / 空值禁用语义，避免管理员可写模板或数据库导入造成任意路径日志写入。

### Changed

- 同步上游 v3.3.1 的 Go 依赖更新：`golang.org/x/net` 升级到 `v0.56.0`，并随 `go mod tidy` 更新 `golang.org/x/exp` 与 `golang.org/x/tools`。
- 新增 `.gitattributes`，约束 Shell 脚本、OpenAPI 生成物、前端测试与 `web/ui/openapi.json` 使用 LF，减少 Windows 下的伪换行差异。
- 更新上游同步策略：记录 v3.3.1 的大规模 `internal/` / React 前端迁移不直接覆盖本项目，后续继续按安全修复、协议能力和 Vue UI 兼容能力选择性移植。
- 收紧 `.gitignore` 并清理本地生成物：保留 `.env.example` 与凭据生成相关源码可追踪，继续忽略设计稿、静态分析报告、增量缓存、运行日志与本地 Claude 配置。

## [3.3.3] - 2026-06-11

### Changed

- 旧 HTML UI 正式退役：删除 `web/html`、`web/assets`、旧模板渲染、旧静态资源挂载和 `/panel/legacy*` 路由，保留新 Vue UI、登录接口、面板 API、设置/Xray 控制器与 `/panel/ui/` 兼容入口。
- 订阅服务移除旧 HTML 可视页，浏览器请求也返回纯文本订阅内容；URI/Base64、Xray JSON、Clash/Mihomo、WireGuard 和 diagnose 输出保持兼容。
- 将 QRious 迁移为新 Vue UI 静态资源，并同步新 UI 构建产物，避免依赖旧 `web/assets`。

### Security

- 统一新 UI 与面板响应的 nonce CSP，移除 legacy UI 所需的 `unsafe-inline` / `unsafe-eval` 例外。
- 登录失败日志和 Telegram 通知不再包含用户提交的明文密码。
- `secret_scan.py` 跳过已从 Git 索引删除但工作区不存在的路径，确保旧资源删除期间密钥扫描仍可运行。

## [3.3.2] - 2026-06-10

### Fixed

- 在新 Vue UI 的 Hysteria2 入站表单中补齐 `QUIC Params`、`UDP Hop`、`Hop Ports` 与 `Hop Interval` 结构化字段，并写回 `streamSettings.finalmask.quicParams.udpHop`。
- UDP Hop 写回时保留 `finalmask.udp` 中的 Salamander 混淆配置、其他 `quicParams` 参数与分享链接 `fm`/`mport` 兼容输出，同时兼容用户输入的 `40000:45000` 端口范围并规范为上游 dash-range `40000-45000`。

## [3.3.1] - 2026-06-10

### Fixed

- 修复 literal `protocol="hysteria2"` 入站在 Xray runtime 与 Xray JSON 订阅中未规范化为 `hysteria` 的问题，避免 Xray-core unsupported protocol、JSON 订阅导入失败，以及 HY2 客户端复制/续期/流量重置路径使用错误凭据字段。

## [3.3.0] - 2026-06-10

### Fixed

- 修复 Hysteria2/HY2 订阅与分享链接的 TLS/QUIC 默认参数：ALPN 默认使用 `h3`，uTLS fingerprint 默认留空，降低客户端指纹冲突、面板配置“假死”和握手失败风险。
- 补齐 Hysteria2 UDP Hop 端口跳跃在 URI、JSON、Clash/Mihomo 与 legacy 导入链路中的 `mport`/`ports` 透传，避免保存或导出后端口范围被重置成“幽灵端口”。
- 对 Hysteria2 `auth`/`password` userinfo 做安全编码与解码，避免特殊字符或双层密码场景触发客户端认证失败、订阅导入失败或隐藏式 404。
- 收紧 WARP Matrix 默认路由：普通 `warp` 出站不再自动生成全局 `MATCH` 路由，降低全局 WARP 造成非对称路由断流的风险。

### Changed

- 发布版本从本版本起对齐 `v3.3.0` 命名，并继续输出 `x-ui-linux-amd64.tar.gz` 与 `x-ui-linux-arm64.tar.gz` 两个默认 Linux 发布资产。
- 同步 README、部署文档、架构文档和 OpenAPI 生成物到 `3.3.0`。

## [3.0.22] - 2026-06-09

### Added

- 新增 `panelProxy` 面板出站代理设置，支持 HTTP/HTTPS/SOCKS5/SOCKS5H，并让 WARP API 请求通过该代理出站。
- Vue Settings 页面新增 `Panel Outbound Proxy` 字段，保持新 UI 与 legacy 设置表单兼容。
- Release metadata gate 新增 OpenAPI 生成物陈旧检查，确保 `docs/openapi/panel-api.yaml` 与 `frontend/public/openapi.json` 同步。

### Fixed

- 对 `panelProxy` 增加保存期 URL 校验，拒绝缺少 host 或不支持 scheme 的代理配置。
- 脱敏无效代理配置日志，避免代理用户名或密码进入面板日志。

### Changed

- 更新上游同步策略基线到 `MHSanaei/3x-ui v3.3.0`，记录本轮 P0-P2 已落地项与仍暂缓项。
- 同步发布版本到 `3.0.22`。

## [3.0.21] - 2026-06-09

### Fixed

- 完善 Vue 面板 OpenAPI 文档页的 `$ref` 展开逻辑，递归解析 requestBody、responses 与 schemas，避免文档页展示未解析的引用对象。
- 未登录访问 `/panel/api/openapi.json` 的隐藏式 404 响应补充 `Cache-Control: no-store`，避免会话恢复后命中旧缓存。

### Changed

- 同步发布版本到 `3.0.21`。

## [3.0.20] - 2026-06-09

### Added

- 新增 Vue 面板内置 OpenAPI 文档页 `/panel/docs`，通过登录保护的 `/panel/api/openapi.json` 展示当前面板 API 契约。
- 新增 `docs/openapi/panel-api.yaml` 与 `tools/openapiexport`，在前端构建时生成 `frontend/public/openapi.json` 并同步到 `web/ui/openapi.json`。

### Changed

- 同步上游 MHSanaei/3x-ui v3.3.0 的可兼容依赖与后端修复，同时保留 SuperXray Vue UI、legacy UI fallback 与 Phase 9/10 边界。
- 强化 OpenAPI 路由漂移测试、运行时 basePath 注入、参数 `$ref` 展示、会话过期跳转、双语文案和无障碍筛选控件。
- 同步发布版本到 `3.0.20`。

## [3.0.19] - 2026-06-06

### Fixed

- 修复新 Vue UI 创建 Hysteria2/HY2 入站时不会自动复用面板默认证书路径的问题，提交前从 `/panel/setting/defaultSettings` 读取 `defaultCert/defaultKey` 并写入 legacy-compatible `streamSettings.tlsSettings.certificates`。
- 增加异步回填保护，避免 HY2 默认证书路径加载完成后覆盖用户已输入的自定义证书路径或 inline PEM 证书内容。

### Changed

- 同步发布版本到 `3.0.19`。

## [3.0.18] - 2026-05-26

### Added

- 新增仓库敏感信息扫描脚本，并接入 release gate，阻止真实订阅链接、代理凭据、UUID、token、私钥和生产数据库内容进入发布流程。
- 新增服务器入站与订阅审计脱敏模板，用于记录生产排障结论，同时保留真实服务器资料在本地私有目录。
- 新增 Gateway 出口验证脚本和生图超时治理执行手册，覆盖 Xray Gateway-facing 端口、SOCKS5H 探测、防火墙证据和回滚检查。
- 新增 `.codex/governance.toml`，明确多代理指令优先级、上下文预算、交接上限和敏感资料处理规则。

### Changed

- 更新 Codex 路由、交接模板、验证矩阵和 release gate，要求文档、治理配置和发布候选包先通过敏感信息扫描。
- 扩展 `.gitignore`，忽略本地生产审计、订阅资料、凭据文件、数据库与运行状态，避免上传 GitHub。
- 升级 `golang.org/x/net` 及相关 `x/*` 依赖，修复 release gate 中 `govulncheck` 报告的 `GO-2026-5026`。
- 同步发布版本到 `3.0.18`。

## [3.0.17] - 2026-05-22

### Fixed

- 修复默认面板入口使用 `/super/` 路径，保持安装脚本生成的 `webBasePath` 与面板首页跳转一致。

### Changed

- 同步 Docker 构建上下文忽略规则，减少无关本地文件进入镜像构建上下文。
- 同步项目架构、API 与 Codex 多代理配置文档。
- 同步发布版本到 `3.0.17`。

## [3.0.16] - 2026-05-16

### Added

- 新 UI 完成 digital banking 风格的运营控制台视觉收口，统一银行蓝主色、成功态绿色、深色高对比面板、移动端抽屉导航与紧凑操作布局。
- 新增 Gateway Egress MVP 生成器，在 Xray 模板编辑流程中生成 Xray 兼容 SOCKS5 inbound、平台域名路由规则和 Super-Code-Gateway CSV 登记清单。
- 新增 `listenHost` 与 `manifestHost` 双 host 策略，分别用于 Xray inbound 监听和 Gateway CSV 登记，支持 Docker bridge 场景使用 Gateway 可达地址。
- 新增 Phase 10+ 出口治理设计草案，保留 `egress_groups`、`egress_nodes`、`egress_probe_results`、`egress_switch_events` 的 schema/API/UI 评审入口。

### Changed

- 明确当前 MVP 不新增数据库模型、不接管 CoreManager、不触碰 sing-box 生产路径，`default-xray` 仍保持只读观察实例。
- 更新 VPN 层出口治理交接文档，要求实施前确认网络可达 host 策略，并禁止当前 MVP 使用 `0.0.0.0` 通配监听。
- 同步发布版本到 `3.0.16`。

## [3.0.15] - 2026-05-16

### Added

- 新增 Xray 页面住宅 IP 池管理界面，支持维护多个 SOCKS5 住宅出站、行级测试与一键应用 AI 平台专用路由。
- 新增 AI 住宅路由模板生成逻辑，通过 `ai-residential` balancer 管理多个住宅出站，并保持旧版 Xray JSON 模板兼容。

### Changed

- 将 Google AI 分流域名收窄到 Gemini、AI Studio 与 Generative Language API 相关入口，避免通用 Google 流量占用住宅出口。
- 同步发布版本到 `3.0.15`。

## [3.0.14] - 2026-05-15

### Fixed

- 修复 Clash/Mihomo 订阅生成时将 VLESS `encryption: none` 误写为 `packet-encoding: none` 的问题，避免严格客户端导入后节点不可用。
- 修复 VLESS + TCP + Reality + Vision 的 Clash 订阅在部分 Reality 原始配置结构下漏出 `client-fingerprint`、`servername`、`public-key` 或 `short-id` 的问题，提升 ClashMI/mihomo 客户端兼容性。

### Changed

- 同步发布版本到 `3.0.14`。

## [3.0.13] - 2026-05-15

### Fixed

- 修复浏览器打开 `/sub/<subId>` 订阅链接时可视化订阅页资源路径错误的问题，恢复旧版同等的订阅信息页、订阅二维码、JSON/Clash 二维码和客户端导入菜单显示。

### Changed

- 同步发布版本到 `3.0.13`。

## [3.0.12] - 2026-05-15

### Fixed

- 修复 `x-ui.sh` 带 UTF-8 BOM 和 CRLF 换行导致 Linux 服务器直接执行 `x-ui` 时无法稳定打开交互式管理菜单的问题。
- 将 `update.sh`、`DockerInit.sh` 统一为 LF 换行，避免发布资产中的 shell 脚本在 Linux 环境出现解释器或语法兼容问题。

### Changed

- 发布门禁新增 shell 脚本 BOM/CRLF 检查，防止后续 Release 再次产出无法直接执行的管理脚本。
- 同步发布版本到 `3.0.12`。

## [3.0.11] - 2026-05-14

### Added

- 增加 AI 平台智能分流与住宅出口运行手册，覆盖 OpenAI/ChatGPT、Anthropic/Claude、Google/Gemini 的域名级路由、住宅 SOCKS 出口、DNS、健康检测、终端泄漏防护边界和回滚步骤。

### Fixed

- 修复新 UI 入站“导出订阅”在订阅开关已启用但公开 URI 尚未保存时提示 `No subscription links are available for this inbound` 的问题，自动复用后端默认订阅地址生成逻辑。

### Changed

- 同步发布版本到 `3.0.11`，并重新生成嵌入式前端构建产物。
- 同步 README、部署指南和架构文档中的当前版本、订阅端口、新 UI 订阅导出能力与 Xray 分流说明。

## [3.0.10] - 2026-05-14

### Added

- 新 UI 入站列表补齐旧 UI 的导出全部分享链接、导出全部订阅、重置所有客户端流量、删除所有耗尽客户端等通用操作。
- 新 UI 入站行操作补齐导出订阅、导出入站 JSON、入站二维码与重置单个入站流量入口。

### Fixed

- 修复新 UI 导出分享链接未覆盖单用户 Shadowsocks 与 `externalProxy` 导出行的问题，保持旧 UI 的 remark 组合规则。

### Changed

- 同步发布版本到 `3.0.10`，并重新生成嵌入式前端构建产物。

## [3.0.9] - 2026-05-14

### Fixed

- 修复新 UI 保存 Reality 入站时允许空 `target` 写入的问题，避免 Xray 因 `please fill in a valid value for "target"` 启动失败。

### Changed

- 同步发布版本到 `3.0.9`，并重新生成嵌入式前端构建产物。

## [3.0.8] - 2026-05-14

### Added

- 增加入站客户端批量生成功能，覆盖 VMess、VLESS、Trojan、Shadowsocks 与 Hysteria 协议。
- 增加入站订阅链接导出能力，支持 URI、JSON 与 Clash/Mihomo 格式。
- 增加客户端跨入站复制与移动能力。
- 增加 Xray 协议工具面板，支持 WireGuard 与 Shadowsocks 密钥生成。
- 增加 `xrayCompat` 与 `xrayProtocolTools` 前端工具模块及回归测试。

### Changed

- 同步发布版本到 `3.0.8`，并重新生成嵌入式前端构建产物。

## [3.0.7] - 2026-05-13

### Added

- 完整支持 HTTP、HTTPS、SOCKS5 与 SOCKS5H 代理 URI 导入。
- Mixed 入站网关代理 URI 同时展示 SOCKS5 与 SOCKS5H 地址。
- 增加代理 URI 导入回归测试，覆盖 SOCKS5H、IPv6、编码凭据与 HTTPS TLS 语义。

### Changed

- 同步发布版本到 `3.0.7`，并重新生成嵌入式前端构建产物。

### Security

- 将运行时 SQLite 数据库文件加入忽略规则，避免本地数据库误提交到版本库。

## [3.0.6] - 2026-05-09

### Added

- 增加 Gateway 本机代理出口模板，支持一键生成供 Super-Code-Gateway 使用的 HTTP 与 SOCKS5 回环代理入站。
- 增加 Gateway Proxy URI 展示与复制入口，直接显示本机代理地址并补充前端回归测试。

### Changed

- 同步发布版本到 `3.0.6`，并重新生成嵌入式前端构建产物。

## [3.0.5] - 2026-05-09

### Added

- 增加统一 `FormSection` 表单分区组件，并为 Inbounds、Settings 表单组织和移动端布局补充源码结构测试。
- 增加 Inbounds 与 Settings 表单重组实现计划，记录新 UI 在不重写业务函数前提下的验证边界。

### Changed

- 重组 Inbounds 编辑弹窗，将 Basic Inbound、WireGuard Settings、Transport Settings、Default Client 与 Advanced JSON 分区展示，保留旧 JSON 同步、协议规则、客户端生成、校验和提交路径。
- 重组 Settings 各 tab 表单，将 Panel、Security、Subscription、Formats、Telegram、LDAP、Backup 工作流统一为公共表单容器和响应式行为。
- 同步发布版本到 `3.0.5`，并将 Go 构建基线提升到 `1.26.3`。

### Fixed

- 修复发布门禁中 `staticcheck` 对未使用订阅辅助函数的阻断。
- 修复 `externalProxy` 端口解析中的 `uint64` 到 `int` 转换风险，避免 `gosec` G115 阻断发布。

## [3.0.4] - 2026-05-05

### Added

- 发布新 Vue 3/Vite 前端 UI，覆盖登录、仪表盘、日志、入站、Xray 配置与设置等核心面板入口。
- 增加 CoreManager 与 sing-box 适配器基础实现，为后续多核心接入保留统一接口。
- 增加新旧 UI 兼容矩阵与订阅输出、入站编辑、客户端/peer 边界回归测试。

### Changed

- 默认发布资产继续限定为 Linux `amd64` 与 `arm64`，并让安装脚本对其他架构给出明确不支持提示。
- 指定版本安装时同步从对应 tag 拉取脚本文件，避免旧版本安装受 `main` 分支变化影响。
- 更新发布、UI-first 迁移和多角色协作文档，补充 Phase 10 门禁与风险接受记录。

### Fixed

- 修复 gosec 对 CSRF session key 名称的误报，保留带原因的安全扫描抑制。
- 强化前端日志渲染、CSP/CSRF、防护测试与旧 UI 兼容路由的安全闭环。

## [3.0.3] - 2026-05-02

### Fixed

- 修复网页左上角徽标缺失问题，将过大 PNG 图片替换为矢量 SVG 格式，双主题适配。
- 新增侧边栏收起状态专用图标（logo-icon.svg），优化 CSS 布局与响应式适配。
- 修复 Release 构建中的二进制版本校验，确保 `-v` 输出与 `config/version` 保持一致。
- 同步 README 安装与 Docker 示例版本到 `v3.0.3`。

## [3.0.2] - 2026-05-01

### Added

- 增加 Xray 协议组合工具，支持常用出站组合与 Argo 隧道配置生成、复制和应用到 Xray 出站。
- 增加协议组合工具、出站地址提取、Windows Xray 二进制命名与客户端 IP 限制解析的回归测试。

### Changed

- 将添加入站、TLS、Reality、VLESS 加密与弹窗确认/关闭等关键按钮调整为中英文显示。
- 将项目版本号提升为 `3.0.2`，并同步 README 与技术文档中的版本引用。

### Fixed

- 修复 Windows 下 Xray 二进制路径缺少 `.exe` 后缀，导致本地运行和工具命令找不到可执行文件的问题。
- 增强 Hysteria/TLS 前后端保存校验，避免非 TLS 安全层或空证书配置进入保存流程。
- 优化客户端 IP 限制任务的 `clients` 解析，避免不含客户端列表的入站设置产生误判或日志噪声。

## [3.0.1] - 2026-05-01

### Fixed

- 修复 VMess、VLESS、Trojan、Shadowsocks 与 Hysteria 编辑入站时客户端列表缺少可编辑 Email 输入框的问题。
- 增加客户端 Email 提交前校验，拦截空值、超长值和包含路径不安全字符的标识，避免无效客户端标识进入保存流程。

### Changed

- 将项目版本号提升为 `3.0.1`，并同步 README 与技术文档中的版本引用。

## [3.0.0] - 2026-05-01

### Fixed

- 修复 Shadowsocks 修改入站时 legacy AEAD 方法残留顶层 server password、客户端缺少 method 导致密码保存后仍无效的问题。
- 修复 Shadowsocks 新增/批量新增客户端时复用首个客户端 method，导致旧数据下新客户端 method 不稳定的问题。
- 修复 Shadowsocks legacy 订阅生成依赖顶层 password 可能 panic 或生成空链接的问题。
- 修复 Xray 动态 API 添加 Shadowsocks legacy AES 用户时 cipher 映射缺失，导致运行态用户添加不生效的问题。

### Changed

- 将项目版本号提升为 `3.0.0`，并同步 README 与技术文档中的版本引用。
- 增强 Shadowsocks 保存前归一化与协议校验，覆盖 legacy、2022 AES 多用户和 2022 chacha 单用户边界。

## [2.9.10] - 2026-05-01

### Added

- 增加主力入站协议服务端校验，覆盖 VMess/VLESS UUID、VLESS Flow 使用组合、Trojan/Shadowsocks/Hysteria 必填凭据与 Shadowsocks 2022 key 长度。
- 增加 WireGuard Peer 订阅元数据，并补齐普通订阅、JSON 订阅和 Clash/Mihomo 订阅导出。
- 增加协议能力矩阵、WireGuard 订阅和协议校验回归测试。

### Changed

- 将项目版本号更新为 `2.9.10`，并同步 README 与技术文档中的版本引用。
- 补充入站创建教程中 Shadowsocks 2022、VLESS Flow 与 WireGuard 订阅填写说明。

### Fixed

- 修复 Shadowsocks 非 2022 AEAD 方法误用 2022 key 生成规则导致的密码无效问题。
- 修复 WireGuard 入站只能页面复制配置、无法被订阅服务发现和导出的问题。
- 修复 Go 侧协议常量缺少 `tun` 导致协议覆盖矩阵不完整的问题。

## [2.9.9] - 2026-04-30

### Added

- 增加入站创建表单双语字段提示与字段级帮助弹窗，覆盖基础信息、客户端、TLS/Reality 与常见传输字段。
- 增加入站表单帮助与 TLS/Reality 前端校验的 Node 回归测试。

### Changed

- 优化入站创建弹窗宽度、滚动区域、客户面板默认展开和 Flow 字段可发现性。
- 将项目版本号更新为 `2.9.9`，并同步部署文档、README 与技术文档中的版本引用。

### Fixed

- 在 Reality 私钥为空、TLS 证书字段为空时提前给出中英双语前端拦截提示，减少提交后才由后端或 Xray 返回错误的情况。

## [2.9.8] - 2026-04-30

### Added

- 增加入站规则创建填写教程，补充常见协议、传输、TLS/Reality 与客户端字段的填写说明。
- 增加入站前端、后端 JSON 解析、cron 防重入和 Xray API 同步锁的回归测试。

### Fixed

- 修复入站列表添加/编辑客户端时前端 JSON 拼接不稳定、路径参数未编码和变量泄漏风险。
- 修复后端入站客户端 JSON 入口在 `settings.clients` 缺失或类型错误时可能 panic 的问题。
- 修复定时任务和前端操作同时同步 Xray API 时可能发生重入和调用交错的问题。

### Changed

- 优化入站创建弹窗字段排列，将基础信息、连接方式、安全层和协议客户端字段调整为更符合填写流程的顺序。
- 将项目版本号更新为 `2.9.8`，并同步文档中的版本引用。

## [2.9.7] - 2026-04-29

### Fixed

- 修复前端入站添加客户端时空 Telegram Chat ID 被序列化为字符串，导致后端解析 `Client.tgId` 的 `int64` 字段失败的问题。

### Changed

- 将项目版本号更新为 `2.9.7`，并同步文档中的版本引用。

## [2.9.6] - 2026-04-29

### Fixed

- 修复 GitHub Release tag 构建时 release notes 无法匹配带日期 CHANGELOG 标题的问题。
- 修复 Docker tag 构建中 `DockerInit.sh` 未设置执行权限导致 buildx 退出 126 的问题。

### Changed

- 将项目版本号更新为 `2.9.6`，并同步文档中的版本引用。

## [2.9.5] - 2026-04-29

### Fixed

- 修复 Docker tag 构建失败：移除默认发布路径对 Docker Hub 凭据的依赖，仅发布小写 GHCR 镜像。
- 修复面板侧栏在非根路径部署时因 `themeSwitcher` 与 logo 路径导致的渲染中断。

### Changed

- 将项目版本号更新为 `2.9.5`，并同步文档中的版本引用。

## [2.9.4] - 2026-04-29

### Added

- 增加 Ubuntu 服务器部署说明，覆盖 amd64 与 arm64 架构、Release 包安装、源码构建、证书配置和常见故障排查。
- 增加开发文档、模块说明和多语言 README/翻译配置校验说明。

### Changed

- 将服务器安装脚本和面板管理脚本的高频交互提示中文化，覆盖首次安装、证书配置、服务启停、Fail2ban/IP 限制和常见状态提示。
- 将 `x-ui setting` 命令的安装期成功/失败输出中文化。
- 将项目版本号更新为 `2.9.4`，并同步文档中的版本引用。

### Fixed

- 修复 Release 资源命名与安装脚本下载路径不一致导致的服务器安装失败风险。
- 修复路径根封装、错误处理、配置 JSON 拼接和前端日志显示相关安全问题。
- 修复 ARM64 构建与验证流程中的 CGO 编译环境约束。

### Security

- 强化 Web 服务安全基线，包括安全响应头、可信代理、Host 校验、限流和敏感配置处理。
- 增加 DOM XSS 回归验证和 Go race 测试验证路径。
