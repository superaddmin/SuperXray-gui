# Clash / Mihomo 多平台策略实施记录

2026-12-07 的方案以 v3.7.7 为起点，提出设置热刷新、DNS 策略、节点排序、模板绑定诊断及规则源配置。以下按 2026-12-10 的 v3.7.8 工作树核对实现。部署方法、具体规则和设置项统一维护在[AI 分流与住宅出口运行手册](../../docs/ai-routing-and-residential-egress.md)。

## 已落地的设计决策

| 原计划 | 当前实现 | 依据 |
| --- | --- | --- |
| M1 设置刷新和 DNS 策略 | 生产订阅控制器注入 `SettingService`。标题、公告、完整模板、路由规则、AI 策略和已保存 Xray 模板等缓存在读写锁保护的快照中。面板写设置递增修订号，下次请求按需重建快照。订阅服务的监听参数和已注册格式、路径由启动时配置决定。 | [订阅服务](../../sub/sub.go)、[快照读取](../../sub/subController.go)、[设置修订号](../../web/service/setting.go) |
| M2 平台规则 | 内置 Claude、OpenAI、Gemini 和 Antigravity 的规则。支持 `claude-only`、`split`、`unified`。完整模板和精简模板各自有输出测试，额外规则在后端校验。 | [策略模型](../../sub/clash_ai_policy.go)、[设置校验](../../web/entity/clash_policy.go)、[输出矩阵](../../sub/subscription_output_matrix_test.go) |
| M3 节点分层 | 排序先考虑模板关联和备注提示，再按平台与 UDP 能力加权，同分保留输入顺序。启用 `subClashAiResidentialOnly` 时接受模板关联或备注提示。零匹配时回退到已有代理并记录 `residentialFallbackUsed`。只有一个成员的组采用 `select`。 | [节点选择](../../sub/clash_proxy_tier.go)、[策略组生成](../../sub/clash_claude_rules.go)、[回归用例](../../sub/xray_egress_binding_test.go) |
| M4 规则源 | 完整模板可通过 `subClashRuleProviderBase` 使用自定义 HTTPS 基址。内置默认基址指向 `release` 分支。需要固定内容的部署可指定不可变版本的基址并独立核验下载结果。 | [基址校验](../../web/entity/clash_policy.go)、[完整模板](../../sub/subClashService.go) |

## 保存、应用和观测的区别

- **配置保存。** Xray 模板经过标准化和配置预检后与测速 URL 一起写入数据库。提交后根据受管核心所用模板更新待重启标记。面板提供单独的重启操作。[保存实现](../../web/service/xray_setting.go) · [Xray 页面](../../frontend/src/views/XrayView.vue)
- **待应用。** Clash 诊断保留运行服务的待重启标志。管理页另将数据库中的模板与最近成功启动且仍运行的核心模板摘要比较；有本地草稿时优先提示未保存。只有测速地址变化时无需重启核心。[运行服务](../../web/service/xray.go) · [诊断](../../sub/subController.go) · [编辑器](../../frontend/src/views/XrayView.vue)
- **出口标记。** SHA-256 用于缓存已保存模板的解析结果。解析器识别特定出站、balancer 和路由引用。诊断中 `xrayResidentialReady` 为真要求识别到出站，且 `ai-residential` balancer 缺席或其 `fallbackTag` 为 `blocked`。ASN、可达性、客户端实际使用的节点和运行中的路由都需要独立测量。[模板解析](../../sub/xray_egress_binding.go)、[诊断字段赋值](../../sub/clash_claude_rules.go)
- **现场证据。** 原方案记录的核对来自源码和开发机，未包含目标服务器的服务状态、实际出口和订阅客户端结果。当前部署应按服务器版本、查询时间和客户端单独记录。[运行手册](../../docs/ai-routing-and-residential-egress.md)

## 验收范围

批量设置在事务提交成功后才递增一次修订号。订阅端通过一条 SQL 读取需要的设置，读取失败时沿用同库最近的完整快照并重试。回滚保留旧修订，换库后首次读取失败返回 503。[批量保存](../../web/service/setting.go) · [一致读取](../../web/service/settings_snapshot.go) · [提交边界与换库测试](../../sub/settings_snapshot_test.go)

| 场景 | 可复核的结果 |
| --- | --- |
| 设置保存后连续取订阅 | 提交前的并发读取得到完整旧值，提交后请求读到完整新值。正文和响应头共用同一快照。完整模板可在同一监听实例中从精简切到完整，再在下一次请求恢复。[刷新测试](../../sub/settings_snapshot_test.go) · [并发请求](../../sub/clash_ai_policy_test.go) |
| 单入站与多候选 | 单成员组使用 `select`。多个成员验证模板关联、备注提示、普通节点、并列顺序和缺少匹配时的回退告警。参见[节点分层测试](../../sub/xray_egress_binding_test.go)。 |
| 配置诊断 | 默认 Clash 路径下 `/clash/:subid/diagnose` 的策略字段为 `aiPolicy`。运行记录可以只取节点数、跳过数、待重启和降级布尔值。参见[诊断结构](../../sub/subscription_diagnostic.go)。 |
| 客户端与生产现场 | 在授权的隔离环境导入与现场相同的客户端版本，核验完整/精简模板、DNS 和订阅刷新。生产记录保留脱敏结论及时间窗口；原规划中的上线测试仍需该环境的独立证据。 |
