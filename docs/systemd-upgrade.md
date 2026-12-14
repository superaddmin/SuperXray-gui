# systemd 在役实例升级

适用于由系统级 systemd 管理的 SuperXray 面板，包括最初用一键脚本安装的节点。首次安装、Docker 和 OpenRC 见[部署指南](deployment.md)。先在隔离节点演练下列流程。仓库未随安装器部署升级作业、回滚定时器或监控机，本文中的作业入口由当次部署在目标机准备并验证。

**停服前必须同时满足三项条件**。服务器本地升级作业可以独立执行，独立回滚定时器已排期，外部监控已从用户路径取得健康基线。缺任一项就保持原服务运行，先补齐条件。SSH 只用于准备文件、提交作业、读取状态及提交验收结果。

2026-12-15 的一次升级中，迁移已完成，SSH 会话在启动服务前中断。systemd 记录的停止至启动间隔为 1,203 秒。主动停止服务后，原 unit 的 `Restart=on-failure` 不会替操作者启动它。远程 shell 的 `trap` 也无法处理所有断连和进程终止情况。

## 停服前

1. **确认操作对象。** 记录匿名节点、唯一变更编号、旧版与目标版、架构、恢复期限及值班人。用已核验的 SSH 主机密钥连接。核对 `systemctl cat x-ui.service` 及 drop-in、实际进程路径、工作目录、用户、环境文件和数据库路径。禁止将密钥、面板路径、完整命令参数、订阅正文或原始日志写入公开记录。
2. **准备候选与回滚副本。** 在服务在线时完成下载、依赖安装、架构与 `SHA256SUMS` 比对、版本和动态库检查。保存旧面板、核心和规则、运行配置、unit、环境、证书和权限信息。用 SQLite backup API 生成一致快照并检查 `PRAGMA integrity_check`。在隔离副本上用候选面板执行 `migrate`，核对账号、入站、配额和计量，按目标配置做核心预检。检查磁盘余量与回滚副本可读性。恢复材料和作业放在安装目录之外，目录权限 `0700`，敏感文件 `0600`。
3. **决定数据库恢复策略。** 在副本上验证旧程序能否读取迁移后的库。兼容时优先仅回退已变更的程序和配置，保留当前库。确需回退库时，在停服前落实写入隔离和回放方案，覆盖管理员、CLI、定时任务和计量写入。无法保护新增数据时先解决兼容或写入隔离问题，禁止安排会盲目覆盖活动库的自动回滚。
4. **启动外部观察。** 在独立监控机持续采集 HTTPS、面板、依赖状态和一条已有业务链路。监控机到目标的路径不得依赖本次 SSH 隧道或待升级的代理。确认有新样本、失败告警和失联告警接收渠道。保留升级前各协议、订阅诊断、出口和预期停用项。见[维护期间的外部验收](operations-readiness.md#升级期间的外部验收)。
5. **确定时间预算。** 示例从定时器启动起算，升级作业最长 90 秒，终止宽限 10 秒，外部确认最迟第 150 秒提交，第 180 秒触发兜底回滚，回滚作业最长 90 秒。按实测迁移和连接时间调整，留出停止作业、调度、复测和恢复余量。触发时间和业务恢复期限分开记录。窗口不足就推迟切换。

## 在目标机准备三个本地入口

用唯一编号隔离每次变更。示例目录为 `/var/lib/superxray/changes/<id>/`，由 root 控制。三个可执行文件分别叫 `switch`、`rollback` 和 `confirm`，均接收同一个编号。它们必须可在无终端、无 SSH 环境、无网络下载的条件下执行。配置、绝对路径、超时与验收策略预先写入受限目录。使用 unit 的实际工作目录和环境设置，勿把任意 `EnvironmentFile` 当成 shell 脚本执行。

| 入口 | 必须满足的执行约定 |
| --- | --- |
| `switch` | 先取得节点互斥锁，只接受当前编号的“已准备且未执行”阶段。复核定时器仍在等待、剩余时间足够和外部基线新鲜。先持久化停服意图，再停服务并确认所有数据库写入者已停。保存并验证停机快照，原子替换同文件系统中的候选文件，执行迁移，必要时重载变更过的 unit，启动服务并限时本机验收。写入“待外部确认”后释放锁。 |
| `rollback` | 独立于升级进程。若升级卡住，先限时终止本编号的升级 unit 及其子进程，再取锁复核状态。编号已被取代、已确认或已恢复时安全退出。尚未进入停服阶段则在锁内标记“已取消”。当前变更逾期未确认必须回滚，按持久阶段恢复或续跑。 |
| `confirm` | 以同一把锁串行处理确认，核对编号、目标版本、升级成功状态及本次外部验收记录。到期、回滚已开始、样本缺失或复核失败均拒绝确认。先原子持久化“已确认”，再停止本次 timer 并检查回滚作业未在运行。 |

每台节点一次只允许一个未结束的变更。任务编号、阶段、启动时刻、截止时刻和备份摘要写入持久状态，通过临时文件同步后原子改名。阶段在危险操作前落盘，恢复入口需核对实际文件与进程，能处理任意两步间被终止的情况。终止或锁获取超时应立即告警并转人工接管，禁止强拆其他任务的锁。每个入口从收到的编号重建路径和 unit 名称，不能依赖调用 shell 的变量。

## 先安排回滚，再提交切换

以下为目标机 root Bash 的调度示例。三个入口需先按上表准备、审阅和演练。先把唯一编号记在受保护的变更单中，以便断线后查找。请勿将 `systemctl stop`、迁移和启动串在 `ssh ... bash -s` 内，也不要依赖 `nohup`、会话内后台任务、`systemd-run --user` 或 `--scope`。

```bash
set -euo pipefail
: "${CHANGE_ID:?set the unique change ID first}"
[[ "$CHANGE_ID" =~ ^[a-z0-9][a-z0-9-]{0,47}$ ]]
CHANGE_START_UTC=$(date -u '+%Y-%m-%d %H:%M:%S UTC')
dir="/var/lib/superxray/changes/$CHANGE_ID"
job="superxray-switch-$CHANGE_ID"
undo="superxray-rollback-$CHANGE_ID"
for entry in switch rollback confirm; do
  test -x "$dir/$entry"
done

systemd-run --system --unit="$undo" --on-active=180s \
  --timer-property=AccuracySec=1s --property=Type=oneshot \
  --property=TimeoutStartSec=90s --property=TimeoutStopSec=10s \
  "$dir/rollback" "$CHANGE_ID"
systemctl is-active --quiet "$undo.timer"
test "$(systemctl show "$undo.timer" -p SubState --value)" = waiting
systemctl show "$undo.timer" -p Triggers -p NextElapseUSecMonotonic
systemctl list-timers --all "$undo.timer" --no-pager
```

将 `CHANGE_START_UTC` 和状态查询所需的编号一并记入变更单。核对触发对象为本次 `$undo.service`，下一次触发时间有效且在预算内。无触发时间、作业不匹配、外部基线过期或保护窗口不足时不得停服。若尚未切换就失去连接，回滚入口应识别未停服阶段并保持原状。此处使用的临时 timer 无法跨主机重启存活。涉及重启时，先准备持久化 unit、开机恢复检查与带外控制台，并在隔离环境验证。

```bash
systemd-run --system --no-block --unit="$job" \
  --property=Type=oneshot --property=TimeoutStartSec=90s \
  --property=TimeoutStopSec=10s --property=KillMode=control-group \
  "$dir/switch" "$CHANGE_ID"
```

提交成功只代表作业已入队。本机检查应确认实际运行的二进制摘要、数据库完整性、面板和 Xray 进程及预期端口。失败时由本地作业释放锁后立即执行 `systemctl start --no-block "$undo.service"`，保留定时器。回滚作业必须独立于升级作业及其进程组。等待外部验收期间不要持锁。

如果定时器到期时回滚服务正在运行，systemd 不会为同一服务排队重试。外部监控还需跟踪恢复结果，回滚中断时按同一编号和已完成的步骤续跑，避免重复覆盖数据。

## 外部确认和解除定时器

从监控机验证实际入口、证书、依赖、订阅内容与真实代理出口。确认样本来自切换后的目标节点，符合[外部验收条件](operations-readiness.md#升级期间的外部验收)。经受信渠道把本次编号、目标摘要、采样时间与脱敏结果交给确认入口。只有外部验收通过且仍在确认窗口内才运行下一段。重新连接后从变更单重建 `CHANGE_ID`、`dir`、`job` 和 `undo`，不要重复创建定时器或提交升级。

```bash
systemd-run --system --wait --unit="superxray-confirm-$CHANGE_ID" \
  --property=Type=oneshot --property=TimeoutStartSec=15s \
  "$dir/confirm" "$CHANGE_ID"
systemctl list-timers --all "$undo.timer" --no-pager
systemctl show x-ui.service -p ActiveState -p MainPID -p NRestarts
```

确认返回后再核对持久状态、回滚 unit 和外部结果。若写入确认后连接断开，回滚入口必须在锁内识别已确认记录并退出，重连后补查定时器。任何人不得仅凭迁移成功、服务 active、单次 HTTP 200 或静默期间没有告警就解除回滚。

## 失联与恢复

- **SSH 断开或返回不确定。** 外部探测持续运行。立即从独立管理通道核对状态，无法确认时保留定时器。按原编号查询下列信息，结合持久阶段和 UTC 日志判定结果。临时 unit 可能已回收，查不到 unit 不能推断成功。禁止盲目重跑升级、重置账户或覆盖数据库。
- **切换失败或确认超时。** 在锁内写入“恢复中”。即使升级进程已退出，提交给 systemd 的启动请求仍可能执行。限时停止 `x-ui.service`，确认没有待执行的启动任务、残留进程或其他数据库写入者后才动文件。无法确认时立即告警接管。
- **恢复原服务。** 尚未替换且原库完整时直接启动原服务。否则按计划恢复旧程序、变更过的配置、核心与 unit，unit 有变化时执行 `systemctl daemon-reload`。保留当前兼容库。确需恢复数据库时，先隔离失败库及全部 WAL、SHM、journal，使用同一时间点的完整停机副本，恢复权限并复查完整性。启动旧版并复核实际版本及新增数据，禁止混用不同快照的文件。
- **已恢复或恢复失败。** 复测旧版真实链路，记录实际运行版本、首个错误、停止到启动和停止到首个业务成功的时长。回滚失败、定时器失效或超过恢复预算时立即通知值班人，从带外控制台接管。保留旧文件、失败现场和监测证据。服务恢复与新版本上线分开报告。

```bash
systemctl show "$job.service" "$undo.timer" "$undo.service" \
  -p Id -p ActiveState -p SubState -p Result -p ExecMainStatus
systemctl show x-ui.service -p ActiveState -p MainPID -p NRestarts
journalctl --utc --no-pager -u "$job.service" -u "$undo.service" \
  -u "superxray-confirm-$CHANGE_ID.service" -u x-ui.service --since "$CHANGE_START_UTC"
```

## 隔离演练与交接

在隔离节点使用测试库和测试账户，覆盖以下场景。输出只保留匿名编号、版本与摘要、各阶段 UTC 时间、定时器状态、外部样本及结论。

| 演练 | 预期结果 |
| --- | --- |
| 监控失联、定时器创建失败或触发时间为空 | 原进程持续服务，未执行停服 |
| 提交后主动断开 SSH，迁移后不再连接 | 本地作业继续启动并接受独立验收。未收到确认则到期恢复旧版 |
| 停服后终止升级进程、模拟迁移失败或端口冲突 | 独立回滚生效，健康检查恢复，无两套进程同时写库 |
| 依赖探针成功但订阅或代理失败、验收机失联 | 未确认，按期限恢复，监控方可见故障与恢复 |
| 正常确认后越过原回滚时刻，再重放旧任务 | 新版持续可用，旧任务安全退出，计量和已提交配置保留 |
