# 外部就绪监测与维护验收

此方案适用于已经提供 `<webBasePath>api/v1/health/dependencies` 的面板。把探测器部署在能走用户访问路径的独立监控机上，面板整体退出后仍能检查故障。探针要求 HTTP 200 和匹配的数据库、Xray、订阅状态；管理员主动停止 Xray、关闭订阅监听属于允许状态。账号登录、订阅内容和代理出口另行验收。[API 契约](openapi/api-v1.yaml) · [订阅验收](server-inbound-subscription-audit.template.md#变更前后的订阅验收摘要)

## 接入已有监控

1. 在监控机上，把 `superxray_dependencies` 模块合入 Blackbox Exporter 的配置。从私有资产清单取每台面板的 HTTPS 就绪 URL，保留有效证书验证与实际 `webBasePath`。示例域名使用保留的 `.invalid` 后缀。[探针配置](../tools/monitoring/blackbox.yml)
2. 把采集作业合入 Prometheus，加载规则。为每个目标指定一个固定的匿名 `node`，并在规则文件独立增加一条同名的 `superxray:readiness_expected` 清单记录。两边名称需唯一且一致；停止采集某节点时保留预期记录，正式退役后再删除。采样与评估周期均为 1 分钟。示例的回环地址适用于监控进程共用网络命名空间的情况，分容器运行时需填写内部服务地址。[采集作业](../tools/monitoring/prometheus.yml) · [告警规则](../tools/monitoring/readiness.rules.yml)
3. 先校验配置，再按现有监控实例的方式重新加载。Alertmanager 按告警名和匿名节点路由到既有接收器；为接收器启用 `send_resolved: true`。在隔离节点演练停机、恢复和维护窗口到期，用接收时间与节点编号核对通知。面板 URL 只放在监控方私有配置，限制对 Prometheus 目标页、Exporter 的 `/probe` 及调试日志的访问。

| 监控结果 | 采样条件 | 运维动作 |
| --- | --- | --- |
| `SuperXrayReadinessFailed` | 最近两分钟至少两份探测样本且全部失败，期间 Exporter 抓取成功。收到成功样本即解除。 | 查实际 HTTP 状态、TLS、路由和依赖状态，结合 unit 确认故障层级。 |
| `SuperXrayReadinessUnknown` | 在预期清单中，一分钟内持续缺乏有效采集：抓取失败、目标缺失，或探测样本已超过 90 秒。 | 单列为采集缺失，先排查监控机、Exporter、配置和采集权限。 |

对运行旧版本的节点先确认功能和路径；404、被反代重定向到登录页或证书错误均会使业务探测失败。Prometheus 自身停机需要上级监控发现。

## 升级期间的外部验收

按[在役实例升级手册](systemd-upgrade.md)从停服前持续观察到回滚期限之后。监控机、告警通道与用户访问路径要独立于升级 SSH 会话和目标节点上的代理。每个节点单独确认，记录变更编号、目标版本、切换前最后成功、首次失败、服务启动、首次业务恢复和验收时间。缺少样本时明确标记未知。

1. 先取得升级前基线。旧版本若无依赖接口，预先记录其可用的 HTTPS 登录页、订阅和真实出口，回滚后用同一组检查验收。新版本应按其接口契约验证。
2. 切换期间保留常规采集，并在独立监控机缩短主动检查间隔。例如每 5 秒一次、单次超时 5 秒，要求切换后至少连续 3 次成功。分钟级告警可能晚于回滚期限，禁止等待通知才判断失败。
3. 对依赖接口执行验证 TLS 的 GET，禁止跟随重定向。要求 HTTP 200、`data.status=ready` 和 `data.database=ready`。需要对外服务的节点还须 `data.xray=running`、`data.subscription=listening`。仅当变更前明确预期停用时接受 `stopped_by_admin` 或 `disabled`。经负载均衡访问时确认采样命中目标节点。
4. 对照基线检查面板、订阅 GET 正文、诊断节点数和实际客户端出口。需要 UDP 时做真实 UDP 请求。版本错误、数据回退、探针不符或任一关键链路失败时立即触发恢复。采集缺失、SSH 失联且未取得有效验收时，保留独立定时器，到期自动回滚。
5. 将本次新鲜验收结果通过受信通道提交到目标机。确认作业核验通过后才解除定时器。到原触发时间后再次查看就绪、重启次数、日志及计量。外部结果与本机记录分别留证。

## 有期限的维护窗口

运维人员在停机前记录变更单、节点编号、计划恢复时间。下面在监控机 Bash 中演示单节点业务告警静默，时长按批准的窗口调整，不得越过必须升级告警的恢复期限。采集、主动检查、采集缺失和回滚失败告警全程保留。提前完成验收或发现异常时结束静默。静默不会确认升级或取消回滚。

```bash
am_url=http://127.0.0.1:9093
silence_id=$(amtool --alertmanager.url="$am_url" silence add --duration=2m \
  --author=oncall --comment='approved maintenance window' \
  alertname=SuperXrayReadinessFailed node=node-01)
amtool --alertmanager.url="$am_url" silence query alertname=SuperXrayReadinessFailed node=node-01
```

验收完成或需要升级告警时，在监控机上单独执行解除命令。

```bash
amtool --alertmanager.url="$am_url" silence expire "$silence_id"
```

## 管理连接与补采台账

12 月 6 日的 11 个目标中有 8 个未取得服务状态。按当时的错误类别保留以下待办；实际资产、SSH 别名、端口和已核验的 SHA-256 公钥指纹应在私有清单内逐台关联。表中编号是待登记槽位，由资产负责人核定对应关系后固定使用。

| 匿名编号 | 上次采集阻塞 | 主机指纹复核 | 服务及业务状态 | 本次 UTC / 下次复查 UTC / 负责人 |
| --- | --- | --- | --- | --- |
| node-01 | 认证失败 | 待核 | unknown | 待填 |
| node-02 | 认证失败 | 待核 | unknown | 待填 |
| node-03 | 认证失败 | 待核 | unknown | 待填 |
| node-04 | 认证方式不匹配 | 待核 | unknown | 待填 |
| node-05 | 认证方式不匹配 | 待核 | unknown | 待填 |
| node-06 | 会话未建立 | 待核 | unknown | 待填 |
| node-07 | 会话未建立 | 待核 | unknown | 待填 |
| node-08 | 未读到 SSH banner | 待核 | unknown | 待填 |

从既有资产管理渠道取得公钥指纹和只读 SSH 别名；先与运维方保存的 known_hosts 条目比对，再使用该别名及其指定身份做一次只读连接。发生指纹冲突、认证失败或权限不足时，将该项标为 unknown，记录失败类别并约定下次采样。以下以 systemd 主机为例，命令只读；原始监听和日志输出留在私有环境。

```bash
readonly_alias=node-01-readonly
ssh -o BatchMode=yes -o StrictHostKeyChecking=yes -o UpdateHostKeys=no \
  -o ClearAllForwardings=yes -o ConnectTimeout=5 "$readonly_alias" \
  'date -u; systemctl show x-ui -p ActiveState -p SubState -p MainPID -p NRestarts -p ActiveEnterTimestamp'
```

在同一已验证会话中，按资产清单设置 `WEB_PORT`、`SUB_PORT`、`INBOUND_PORT`。用 `ss -Hlntp "sport = :$WEB_PORT"`、`ss -Hlntp "sport = :$SUB_PORT"` 等逐个核对 TCP 监听；预期提供 UDP 时加查 `ss -Hlnup "sport = :$INBOUND_PORT"`。记录可见的 PID 与归属，权限不足的字段留为 unknown。按固定 UTC 窗口检查 `journalctl -u x-ui --since ... --until ...`，归档错误类别及计数。OpenRC 与容器分别按实际服务管理器核查进程和日志。

变更前后各记录一次面板与 Xray 版本、服务/PID、业务监听、依赖探针结果和订阅验收摘要。临时测试进程使用独立端口并记录 PID，结束时回收该进程。以受影响订阅的真实客户端连接复核出口；结果失败时按变更前二进制和配置回退，并复查服务、监听及订阅。正常停机演练和端口占用演练均在隔离节点进行。

## 隔离验收

在仓库根目录 PowerShell 中执行。以下容器只读挂载示例配置，禁用外部网络，不加载生产目标或通知渠道。首次运行需要先取得列出的版本镜像。

```powershell
$mount = "type=bind,src=$((Resolve-Path -LiteralPath tools/monitoring).Path),dst=/checks,readonly"
docker run --rm --network none --mount $mount -w /checks --entrypoint /bin/promtool prom/prometheus:v3.5.1 check config prometheus.yml
docker run --rm --network none --mount $mount -w /checks --entrypoint /bin/promtool prom/prometheus:v3.5.1 test rules readiness.test.yml
docker run --rm --network none --mount $mount prom/blackbox-exporter:v0.27.0 --config.file=/checks/blackbox.yml --config.check
docker run --rm --network none --mount $mount --entrypoint /bin/sh prom/blackbox-exporter:v0.27.0 /checks/test-probe.sh
```

`promtool` 应报告 `SUCCESS`。探针测试使用容器回环 HTTP 服务，校验正常状态、允许停用、依赖异常、登录页、404、临时进程端口冲突、服务停止与恢复。规则用例验证连续两次失败、恢复后解除、采集方失败和目标清单缺项。[规则用例](../tools/monitoring/readiness.test.yml) · [回环探针测试](../tools/monitoring/test-probe.sh)
