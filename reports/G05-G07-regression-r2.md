G08 TECHNICAL GATE: GO

# L-AI Gateway · G05–G07 第二轮独立联合回归

2026-12-19 · M1 静态单候选、每请求一次尝试 · 本地集成快照

**技术结论从 NO_GO 调整为 GO。** 决定结论的证据是独立竞争试验中的 40 次正费用完成全部入账、反向 40 次合法释放后供应商零接收，以及取消后受信补证可以在原连接退出后完成。另有 20 次真实回环正费用补证，未出现已执行却记为 RELEASED。G06、G07 原始专项答复已逐字核回。V12–V21 全部通过。

**流程仍未解锁。** G03–G07 五卡均未正式验收。这里仅判断当前代码能否支持 G08 集成，未批准启动、未执行 accept、未改 progress。只取 HEAD 会丢失必要实现，本结论不适用于该版本。

## 1. 当前完整集成基线

按要求依次执行 `git rev-parse HEAD`、`git status --short --untracked-files=all`、`python3 tools/plan.py check`、`python3 tools/plan.py status`，各退出 0。计划有 20 卡、57 场景、2 项已人工验收。分支 `main`，HEAD 与本地 `origin/main` 均为 `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6`，未访问远端。单工作树，无暂存或未合并项。G05 为最近提交，G04、G03 对应 `35432ae`、`845af55`。

- 开始时跟踪文件 29 个已修改，增加 924 行、删除 167 行。包括 G03 回环服务、G04 入口/认证及 TCP、G02 `internal/ports/resume.go`、账本、定价测试、实库用例及原报告。未跟踪 55 个，分布为 provider 18、stream 12、store 3、迁移 1、账本集成测试 7、向量及跨卡测试 5、报告 9。
- 受测 177 个文件。把 Git 列出的全部跟踪及未忽略的未跟踪文件复制到隔离目录，插入独立探针前与工作区清单摘要相同。复算命令如下，排除本报告，保留上一轮报告。

```sh
git ls-files --cached --others --exclude-standard -z -- . ':(exclude)reports/G05-G07-regression-r2.md' | xargs -0 shasum -a 256 | shasum -a 256
```

SHA-256 为 `15d0432dbb632876a0220b60809db6fb6c9f6876fc97c27d0f06444a4feca630`。本次在仓库中仅新增本报告。没有改动其他文件、提交或部署。

|范围|实际核对|
|---|---|
|G03、G04 与共享端口|`internal/testprovider` 接收与退出记录、`internal/access/common`、`internal/auth`、`internal/access/tcp/server.go` 整连接写期限、`internal/ports/resume.go` 取消时保留失败均在当前树，并通过相关 race 和实链预演。|
|G05|`internal/store`、`internal/pricing`、`migrations`、`test/integration/ledger` 按上面清单算法取摘要 `2f657dee09d639788667266b3d7a71629ad8215033468f7b266bae8d1183a41c`。修复由现有差异和新文件组成。核到 [002](../migrations/002_ledger_guards.sql)、receipt、nocharge、send_race、nocharge_test、检查点、提交故障、跨进程和终态测试。未假设有独立 G05 补丁包。|
|G06|[专项 R2](G06-evidence-r2.md) 的联合范围摘要 `91e2a26e7ce4cdf66b3684ca81932015ecdf141f8d094c02a75d77d187a29482` 一致。`testdata/openai` 下 completion.json、unsupported.json、interrupted.sse、usage.sse 齐全。本机历史 G06-fix.patch 摘要 `90a2ab5710b5bc544b0e880c12085d6a0defe609f284906050a958e3b05f63c2`，`git apply --check -R -p1` 退出 0，仅检查。|
|G07|[专项 R2](G07-evidence-r2.md) 附录 B 的 19 个当前文件逐一匹配，含 `testdata/stream/evidence_test.go`。在内存中按差异逆推 5 个变化文件，连同 3 个未变化文件，修前摘要 8/8 匹配。57 文件联合范围摘要 `fa5c3be5bc2741a2f2737b78a955c8a5f83b3dd934bcc56348255e04d3d04623`。|

### 原始材料及完整性

已核对 [AGENTS](../AGENTS.md)、[G05](../tasks/G05.md)、[G06](../tasks/G06.md)、[G07](../tasks/G07.md)、[G08](../tasks/G08.md)、[验收表](../tests/acceptance.csv)、相关架构、路由、账本、API 文档与契约、G03–G07 交付报告、[G05 修复](G05-fix.md)、[G06 修复](G06-fix.md)、[G07 修复](G07-fix.md)、[上轮联合回归](G05-G07-regression.md)、[G05 修复 R2](G05-fix-r2.md) 和上述两份专项证据。以下按原始发现编号核账。

|原始材料|来源和核法|原文 SHA-256|
|---|---|---|
|[G05 专项](/Users/Admin/.codex/visualizations/2026/12/18/01a288ff-6119-7d91-b776-4e3a06bb0a94/G05-independent-review.md)|402 行，6 项|`4d081f9af699ee24ba51e5f7f6e2beeef30bd387dfe79427499695d6bc94eb22`|
|G06 专项|会话 `01a288f6-4bf8-7433-922d-f7d35fe956e5`，回合 `01a28c3a-42a4-7880-9020-15bdf293d7d1`。原最终答复与 R2 附录 A 逐字一致，59,974 字节、1,418 行，5 项|`986a472e34ca63b97566d12e8304977fe520c01414a92e6961c24902704b1f90`|
|G07 专项|会话 `01a288ff-373b-7a12-800c-8005c131339e`，回合 `01a28c3d-0416-7f41-8748-36df7b3255bb`。原最终答复与 R2 附录 A 逐字一致，57,692 字节、1,389 行，4 项|`ecb34f8ad3397c86b34f413a292138a8197d1fdb5c719497f4e533a62f96519a`|
|[原联合 Review](/Users/Admin/.codex/visualizations/2026/12/19/01a28c53-b4da-7e80-a6ca-ed69497d9e3d/G05-G07-joint-review.md)|815 行，JR-01 至 JR-10|`399830ca5892a87be5b20ea2fad61b917456fe7ede713043ddbe5c9852b9e346`|

G06、G07 修前原文都判 BLOCK。本轮可确认发现清单完整，未恢复当时所有临时运行日志或整棵旧工作树。当前证据来自重跑。没有发现负责人明确批准替代基线的记录，未用“建议确认”代替批准。

## 2. 原始问题追踪矩阵

原编号 **25 项**，P0 3、P1 14、P2 7、P3 1。上轮 22 项验证修复、3 项部分修复。本轮 **23 项验证修复，2 项仍部分修复**。表中省略测试名前缀 Test。路径以 `internal` 下相应包为准。RG 编号与原编号的关系单列。

|原编号|等级|触发、实现落点和本轮反证|状态|
|---|---|---|---|
|G05-P0-001|P0|小快照覆盖大快照。store/finish.go 逐维校验、按锁定价格复算。UsageHistory、ProcessRace 拒绝回退和交叉增长，保留总量 2,100，结算 5,400,000。|VERIFIED_FIXED|
|G05-P0-002|P0|无版本账单初结与复用。classify 拒绝 VerifiedBill，ApplyBill 独占账单入口。BillEntrance、UpgradePopulatedLedger、V14 证实行归属唯一、旧版不覆盖。|VERIFIED_FIXED|
|G05-P0-003|P0|发送后回退再授权。002 状态边保护，StatusGuard 拒绝回退，ProcessRace、CommitUnknown 无二次许可。|VERIFIED_FIXED|
|G05-P1-001|P1|结清后交付事实丢失。store/receipt.go 单向补记。Delivery、DeliveryOnly、RGWire 两种末次 Flush 失败均留标志且扣款一次。|VERIFIED_FIXED|
|G05-P1-002|P1|未执行与后到正账单双成功。finish.go 持锁检查既有事实。ExecutionConflict、GatePending 两种锁序均拒绝冲突方。|VERIFIED_FIXED|
|G05-P1-003|P1|后继预算失败或取消无法收尾。receipt.go 与 reserve.go 用请求锁仲裁。FallbackClose 关闭先赢并发归零，后继先赢保留新尝试。|VERIFIED_FIXED|
|G06-P1-001|P1|取消抹去已解码用量。openai/receipt.go 记录完整帧。CancellationKeepsDecodedEvidence、RGLink/after-open 证明完成后仍可结算。|VERIFIED_FIXED|
|G06-P1-002|P1|累计回退、改变输入、同值尾确认丢失。decode.go、receipt.go 先核来源再去重。ContradictoryUsage、UsageFinality 和 RGWire 三分支通过。|VERIFIED_FIXED|
|G06-P1-003|P1|BOM 吞首帧。sseparse/reader.go 只处理绝对起点。BOMFirstDelta、BOMBoundaries、bom-error 验证分片、内嵌和首帧错误。|VERIFIED_FIXED|
|G06-P2-001|P2|在用缓冲提早退槽。reader.go、openai/stream.go 按持有期归还。ExpansionLifetime 与 BufferedJSONSlots 检验满槽拒绝、释放后可再借。|VERIFIED_FIXED|
|G06-P2-002|P2|响应头后残缺 JSON 持槽。adapter.go 正文有期限。JSONFirstEventTimeout 和独立 GateDefault 默认 25.002 秒退出。|VERIFIED_FIXED|
|G07-P1-001|P1|整连接停读卡住流重置。access/tcp/server.go 增写进展期限。V21HTTP2ConnectionStall 三轮均排空，单流停读另由 GateDrainPG 验证。|VERIFIED_FIXED|
|G07-P1-002|P1|共享额度耗尽时终止帧饥饿。stream/buffer.go、wire.go 留 169 B。V20TerminalUnderPressure 在 4 KiB 压力下终点唯一。|VERIFIED_FIXED|
|G07-P1-003|P1|Next 与取消同时到达，失败类型被遮蔽。ports/resume.go 保留失败，完成读回执。ReadDeadlinePreservesFailure、JR02EvidenceAtCancellation 三种边界通过。|VERIFIED_FIXED|
|G07-P2-001|P2|逐帧分配及重复扫描。stream/wire.go 直接编码。BenchmarkSSE 五类各三次均为 1 alloc/op，转义限额通过。|VERIFIED_FIXED|
|JR-01|P1|早期量和尾部同值无法区分。保留 ReceiptStream.Receipt 的 UsageFinal，RGWire/early 待核、confirmed 仅扣一次。|VERIFIED_FIXED|
|JR-02|P1|完成与取消乱序。RGLink/after-open、RGWire/cancel、JR02EvidenceAtCancellation 保留先到事实，取消不补成功终点。|VERIFIED_FIXED|
|JR-03|P1|持久化后末次交付失败。RecordDelivery 补记。flush-json、flush-sse 各一笔费用，均无追加终点。|VERIFIED_FIXED|
|JR-04|P1|**上轮部分修复**。旧失败或取消解冻已发送尝试。send.go、finish.go 分离发送者与旧租约。独立 40+40 次，见第 3 章。|VERIFIED_FIXED|
|JR-05|P1|无身份账单和否定证据冲突。BillEntrance、ExecutionConflict、GateJR04 的行号、修订、重放和冲突拒绝通过。|VERIFIED_FIXED|
|JR-06|P2|后到待核快照被静默覆盖或忽略。UsageHistory 拒绝无依据增长，同值重放不刷新行，已核实的增量可结。|VERIFIED_FIXED|
|JR-07|P2|**上轮部分修复**。FallbackClose 可主动关闭。释放后保留 RUNNING、下一次 Reserve 前崩溃的扫描仍缺，归 G09/G12。M1 不保留后备请求。|PARTIALLY_FIXED|
|JR-08|P2|终结前丢供应商号。BindProviderRequest 检查点和 ProviderCheckpoint、RGWire/dbfail 证明末次回滚后 ID 仍在。|VERIFIED_FIXED|
|JR-09|P2|配置失效后取不到幂等指针。LookupRequest 无需新候选。三轮 same100 逐个解析 409 指针并核对获胜 ID，异项目查询拒绝。|VERIFIED_FIXED|
|JR-10|P3|**上轮部分修复**。AbandonBufferedOutput、CancelIdleAndDrain 和预演均能回收。ports.Sink 仍不含 Close，G08 工厂须持有具体清理句柄。|PARTIALLY_FIXED|

**防止重复记账。** RG-01 是 JR-04 的复现别名，计一次。上轮另增的 **RG-02 · P2** 独立于原 25 项。本轮受信恢复路径验证修复，旧普通入口仍拒绝，见第 4 章。连同 RG-02 共 26 个不同追踪项，24 项验证修复、2 项部分修复。未将两份历史材料的恢复再计成缺陷。

## 3. JR-04 独立复现及修复验证

### 3.1 试验设计与判废条件

从[上轮第八章](G05-G07-regression.md)提取最小探针，旧 FAILED 分支本轮通过，`SENDING` 保留冻结。再单独编写 `TestGateJR04`，未调用开发方的 TestJR04 或使用其结果作断言。借用仓内隔离建库、合成输入、计数和对账辅助，独立控制两个运行角色连接、供应商、竞争顺序、行级查询和预期金额。**任一确有正费用的完成请求被记为 RELEASED，立即 BLOCK，即使四组对账均为空。**

1. 每例从新 schema 开始，两个独立 pgxpool 各限 1 连接，校验 `pg_backend_pid()` 相异。观察者先读到同一尝试 RESERVED/HELD，预先构造 FAILED、CANCELLED。另用管理连接读表和控制锁序。每例 1 请求、1 步、1 尝试。
2. 发送先赢的 40 例中，20 例用 `BeginSendWithPermit`，20 例用 `BeginSend`，每次只选一个。G03 固定 seed 804、3 个生成单元，G06 真实回环 POST、Open、ReadStream。等接收计数、退出回调、完整 JSON 和最终用量全部到齐再打开通道屏障，暂不执行正常 Finish。20 例先绑定供应商号，另 20 例到 Finish 才绑定。
3. 每例旧回执均依次试两种状态，FAILED 和 CANCELLED 各先试 20 例。两状态和允许后备的失败各走普通 Finish 与旧 FinishAfterSend，再试单独 NotExecuted、单独 NoCharge、ReleaseExpiredReservation。每例 9 次共 **360 次拒绝**，仅接受无效状态转换或无效证据。核实冻结未动、无 RELEASED 事件后放行实际用量、重复终结和账单。
4. 反向用管理事务锁住任务行。等待 `pg_blocking_pids` 显示释放者被管理员阻塞、发送者被释放者阻塞，才提交管理事务。释放者先成功，带凭据授权、其重试、普通授权均失败。再重放原合法释放。无固定 sleep 决定顺序。
5. 每阶段既读 GetRequest 又按账户汇总 `budget_postings`，与 `budget_accounts` 的 held、spent 逐一相等，检查负冻结条数、请求/尝试状态、任务三计数、outbox 事件种类和分录数。只有 SETTLED 可见实扣值。供应商计数另取，不从网关授权次数推断。

### 3.2 独立结果

|顺序与分组|样本|供应商实际接收 / 完成|结果|
|---|---:|---:|---|
|发送先赢，旧 FAILED 先试|20|20 / 20|早绑 10、晚绑 10。两类旧回执均拒绝，20 次正常结算并完成修订。|
|发送先赢，旧 CANCELLED 先试|20|20 / 20|早绑 10、晚绑 10。相同结果，无错误释放。|
|合法 FAILED 先释放|20|0 / 0|FAILED / FAILED / RELEASED，原尝试不能获许可。|
|合法 CANCELLED 先释放|20|0 / 0|CANCELLED / CANCELLED / RELEASED，原尝试不能获许可。|

例证为发送先赢首例后端 `57376/57377`、反向前两例 `57497/57498` 与 `57500/57501`。每例均独立建库对象，模拟号 `fake-1` 只在该例内关联。独立主样本固定为 **80 次**。仓内开发用例另覆盖 3 种回执 × 2 种顺序 × 20 次 × 4 轮。兼容工具链复跑也未并入 80 次。

### 3.3 修复为什么成立

[send.go](../internal/store/send.go#L69) 只在确认提交后发放绑定原账本及完整 Lease 的不透明 SendPermit。丢失提交确认不会产生可用凭据。[finish.go](../internal/store/finish.go#L152) 持锁重读，对已离开 RESERVED 且尚未释放的尝试，普通 Finish 和旧 FinishAfterSend 都不能新引入免费、未执行或部分否定证据。已知执行、流式进展、用量和已验证费用另受 [classify](../internal/store/finish.go#L29) 约束。只有首次从 HELD 结束才归还并发。**凭据只确认发送权归属**，持有者仍须具备独立的未执行且免费依据。绑定请求号本身不证明成本。

## 4. 取消后 PENDING 补证与 RG-02

上轮最小探针的 `late-proof` 原样复跑仍报 `invalid state transition`。它要求任何仅持旧租约者以普通 Finish 把 CANCELLED/PENDING 变为 RELEASED。该要求与 JR-04 的发送权隔离冲突。**旧调用不兼容，受信补证需求已实测满足**。原持有者使用 SendPermit.Finish，独立恢复方使用 [NoChargeResolver](../internal/store/nocharge.go#L40)。后者按内部证明 ID 向预置可信查询取证，5 秒上限，取证在事务前，持锁后复核归属和状态。调用者不能在 ResolveNoCharge 参数里直接填写结论。

独立 `TestGatePending` 每轮 14 个子场景，共 10 轮、140 个子用例。先重复提交取消，逐层核实 CANCELLED/CANCELLED/PENDING，冻结 8,000,000，账面已花 0、查询实扣为空，步骤/尝试/并发 1/1/0，2 事件、6 分录。以下每项均保持取消终态、步骤与尝试各 1、并发 0。

|输入与对照|独立结果|
|---|---|
|可信未执行且免费|关闭原发送池，在另一池以相同内部证明编号补证两次。RELEASED，证明编号留存，3 事件、9 分录。另一组原发送者持许可重放三次结果相同。|
|已执行且权威零额|带归属、行号、版本的零额账单三次，SETTLED，查询明确返回 0，后到免费证明拒绝。|
|已执行且有正费用|可信用量 1+3，按价目复核 26,000，三次 Finish 仅结一次。另见下方真实回环 20 次。|
|未知或证据缺失|查询无记录、只有未执行而费用未知、旧取消重放均保留 PENDING 和原冻结。未按期限或缺账单推定免费。|
|错误归属|每轮分别改变证明 ID、租户、项目、主体、请求、尝试、序号、冻结、价格版、截止、供应商账户、请求号、缺失请求号，13/13 均拒绝。|
|矛盾证明|执行过却称免费、否定执行却带用量或正额、拿账单充当免费证明均拒绝。已存使用量、已执行或曾 STREAMING 三组中，受信查询与发送者均不能否定历史，后续合法账单可结。|
|重复、并发补证|两独立池 12 路同证明，随后重放原取消。仅 1 个 RELEASED 事件，每层一次负冻结分录，3 事件、9 分录。|
|并发版本账单与补证|任务行等待链强制两种顺序各 10 次。账单先赢为 SETTLED(27,000)，证明先赢为 RELEASED。冲突方首次和再试均明确拒绝，胜方幂等。两组均只解冻一次。|
|查询中途账单落库|阻塞可信查询时该池占用 0，另一池先入账 26,000。迟到免费证明被拒，保留 SETTLED。|

并发互斥试验刻意输入互相矛盾的合成主张，未发生供应商实际执行。它证明锁内冲突处理，不能以先后顺序鉴别哪份外部材料真实。生产证明源必须验证身份与归属，矛盾需留待核查。已知执行另作强制反证。

**独立实收补证 TestGateLatePhysical。** 20 次均由 G03 接收并完成 1 次，持有 G06 真实完整回执。人为延迟把费用交给账本，先仅记 Executed、取消与 PENDING。普通入口、凭据持有者、独立查询三路否定证明全部被拒，冻结未动。随后跨池提交实际最终用量并重放，20/20 得 CANCELLED/CANCELLED/SETTLED，每层实扣 26,000、冻结 0，3 事件、9 分录，并发始终 0。这里控制的是证据到达顺序，实际客户端断流另见第 8 章。

## 5. 供应商执行与实际账务交叉验证

以下金额均为单层 USD nanos。租户、项目、任务三层约束同一费用，不能把三层相加当作用户支出。下表为独立 JR-04 每例逐阶段结果，事件数和分录数为该例累计值。

|阶段|供应商接收 / 完成|请求 / 尝试 / 计费|每层冻结|每层已花|并发|事件 / 分录|
|---|---|---|---:|---:|---:|---:|
|预占并由旧连接观察|0 / 0|RUNNING / RESERVED / HELD|8,000,000|0|1|1 / 3|
|完整执行，9 次旧入口拒绝后|1 / 1|RUNNING / SENDING / HELD|8,000,000|0|1|1 / 3|
|实际 Finish 及跨池重放|1 / 1|SUCCEEDED / SUCCEEDED / SETTLED|0|26,000|0|2 / 6|
|ApplyBill v2|1 / 1|SUCCEEDED / SUCCEEDED / SETTLED|0|31,000|0|3 / 9|
|v4 后乱序、重复与冲突重放|1 / 1|SUCCEEDED / SUCCEEDED / SETTLED|0|29,000|0|4 / 12|
|反向独立样本，合法释放先赢|0 / 0|FAILED 或 CANCELLED 同态 / RELEASED|0|0|0|2 / 6|

供应商端 `Received()`、received 和 complete 回调各为 1，完成记录 Sent=1、有结束时间。读到一个非空内容、一个用量事件、一个 End，回执 Executed、Complete、UsageFinal 同时成立，输入 1、输出 3、总量 4。按预占时锁定的价目计算 26,000。v2、v4 对同一行逐层新增 +5,000、−2,000。两轮重放 v3 的 90,000、v1 的 0、v4 同额、原成功和旧失败/取消，最终仍 v4。v4 异额 30,000 被拒。逐账户负冻结条数均为 1，正费用组 RELEASED 事件为 0。

[四组对账](../contracts/reconcile.sql)按余额、层数、任务计数、事件归属顺序读取。正式单轮 176 次，172 次全零，四个受控异常分别返回 `[1,0,0,0]`、`[1,3,0,5]`、`[0,0,1,0]`、`[0,0,0,3]`。PG race 三轮 528 次，516 次全零，四种预期异常各 3 次。独立 JR-04、补证、实收补证、联合链路和带账本慢读/排空分别 280、610、80、78、18 次，合计 **1,066 次全零**。上轮误释放也能对平，故以物理执行、费用及分录共同决定放行。

## 6. G05 验收结果

**技术通过。** 四项均在真实 PG16 上跑普通一次、race 三次。金额是单账户值。

|验收项|本轮观测|结果|
|---|---|---|
|V12|四轮日志均为池连接 16、100 路同键同体、预占 1、同 ID 冲突 99、发送许可 1。无任务例为 1 事件、2 分录。|PASS|
|V13|任务 12,000,000 竞争两次 8,000,000，仅一胜。三层各冻结 8,000,000，步骤/尝试/并发 1/1/1。|PASS|
|V14|三路重复初结只扣一次 5,400,000。依次 1、4、4、3、2，重放初结，拒绝同版异额。最终 v4 实扣 4,000,000，冻结 0，4 事件、12 分录。|PASS|
|V15|末层差 1 全部回滚。写分录后注入 LG099 未留部分结算，仍冻结 8,000,000。撤故障后原笔结清 5,400,000。|PASS|

[提交故障](../test/integration/ledger/commit_test.go)真实丢失 COMMIT 响应，池槽能再借。预占不交付不确定租约，授权不交付不确定凭据，已提交的初结和更正重放不重复扣款。[进程争用](../test/integration/ledger/process_test.go)观察两个后端排队，校验同租约授权与用量冲突。带数据升级、权限、末层取消、价格溢出、原持有者拨号失败及跨租约错用也已执行。002 必须随本基线装配。

## 7. G06 验收结果

**技术通过。** 传输端只执行一次 RoundTrip。实际接收数由回环服务读取。无代理、无跟随重定向、无业务重试，出站为 HTTP/1.1，入站 H2 单列。

|验收项|本轮观测|结果|
|---|---|---|
|V16|SnapshotsWaitForDone、BlockedReader 证明 finish、空 choices、延迟 DONE 期间不提前结束。总量 4 只有早期来源时待核，同值尾确认两次只扣 26,000，4→3 保留 4 并中断。|PASS|
|V17|307、308 源各接收一次，目标零接收。复用连接中断含预热仅 2 次物理接收、1 次复用，无第三次。联合预演 307 实收 1，未另发。|PASS|
|V18|正文后、usage 前断开，实收 1、保留 8,000,000 冻结，实扣为空。已提交流只写一次 error、无 DONE。正常终点缺量另为 SUCCEEDED/PENDING。|PASS|

首帧 BOM、拆包、粘包、EOF、完整帧后取消、Body 无 EOF 的关闭均有覆盖。32 个 JSON 结果未消费时再调未发第 33 次，归还可再借。独立残缺 JSON 测试用 32 秒父期限，默认正文期限在 25.002 秒触发，父上下文仍有效，上游只接收一次并退出，证据为 PossiblySent/CostUnknown。回执要保留到关闭后读取，不能靠已交付的事件数判断是否有最终用量。

## 8. G07 验收结果

**技术通过。** Sink 单写者，写头前置 committed，取消回调不写正文。终点由外部在持久化后交付。实例字节额度与下游交付、账本并发分别取证。

|验收项|本轮观测|结果|
|---|---|---|
|V19|role 后错误，模块零写头、零写、零 Flush，联合回环返回 502，零 DONE。|PASS|
|V20|正文提交后可写时仅 1 个 error、0 个 DONE、无二次 WriteHeader。若写失败则停止。4 KiB 压力下仍保留 169 B 终止额度。|PASS|
|V21|原帧与转义后 256 KiB 边界、超限、慢写、同连接隔离通过。TLS H2 流窗口 16 KiB、写 128 KiB，模块写期限 250 ms。整连接阻塞三轮均在虚拟 5 秒写超时、10 秒 Handler 退出，连接槽复用。|PASS|

- **真实取消。** RGWire 在 Start 后未见正文时取消 H2，以及客户端读到 1 字节后取消，三轮共 6 次。每次模拟供应商接收 1、观察到 cancelled，终态 CANCELLED/PENDING，保留冻结，零正常 End。另一组模块测试确认单流重置前后同 TLS 连接兄弟流能完成。
- **实库背压和排空。** GateDrainPG 用 tcp.New、校验 TLS 的真实 H2 客户端、G06 回环 SSE、G07 和三层 PG。客户端读到大帧开始后停读，300 ms 写期限触发，远端观察到取消，同连接旁路请求在故障前后均 204。账本从 STREAMING/HELD 到 CANCELLED/PENDING，冻结保持、并发归零。另一组首字节后 Shutdown，先见监听关闭、排空尚未返回，再放行尾帧。结清 26,000 后唯一 DONE，Shutdown 和 Serve 均正常结束。各三轮，每例 1 POST、Used 和 Charged 均归零。
- **资源回收。** CancelBlockedIO 覆盖阻塞 Write 和 Flush。CancelIdleAndDrain 每轮 64 SSE 加 64 JSON 取消，重复 Close 后计数为零。CancellationAndEnd 每轮 32 次交错，最多一个 DONE。整连接阻塞试验用真实 TLS/H2 协议、net.Pipe 和受控时钟，与实际 TCP 流控试验分开计。未据短测推断长期 RSS 或所有调度下无泄漏。
- **基准。** 单核三次中位数，16 B、256 B、4 KiB、64 KiB、转义分别为 433.9、628.3、3,522、48,338、2,618 ns/op。五类均 1 alloc/op。仅比较当前编码路径，不外推吞吐容量。

## 9. 跨模块异常场景

### 百路同键联合预演

在隔离副本用测试装配串起已存在的 G04 认证与解析、G05 LookupRequest/Reserve/BeginSendWithPermit、G06 适配器与 G03 回环、G07 Sink。核验 TLS 证书链和 ALPN h2。读取器暂存 End，在独立 3 秒清理上下文内先 Finish，再发送终点，最后 RecordDelivery。没有编写 G08 应用或注册正式路由。仅预演把 MaxActive 设成 100，让全部竞争者到达幂等层。默认 32 个活跃槽、32 个等待槽，过载可先返回 429。

|轮次|客户端 200 / 409|409 中正确原 ID|供应商接收|请求 / 尝试|每层实扣 / 冻结|事件 / 分录|DONE / error / 余留额度|
|---|---|---|---:|---|---|---|---|
|第 1 轮|1 / 99|99 / 99|1|1 / 1|26,000 / 0|2 / 4|1 / 0 / 0|
|第 2 轮|1 / 99|99 / 99|1|1 / 1|26,000 / 0|2 / 4|1 / 0 / 0|
|第 3 轮|1 / 99|99 / 99|1|1 / 1|26,000 / 0|2 / 4|1 / 0 / 0|

逐个解析响应体中的 `error.code=request_exists` 与 `error.request_id`，同服务器冲突 ID 及获胜请求 ID 比较。胜者用量均为 1+3，按租户、项目两层复核。异项目用 Ledger.GetRequest 得 NotFound，未把它当成正式 HTTP GET 的 404 验收。独立 RGInstances 再以同进程两池各 50 路复验三次，各轮 1 许可、1 POST、1 次结算。

### 上轮 24 项逐项复核

H 为每层 8,000,000，C 为每层 26,000。R/A/B 分别表示请求、尝试和账务。两执行状态相同时只写一次。提交指下游业务响应，错误映射另记。**24 项均未允许重发或切换。** 标为模块或分段的行不声称已运行后续卡的自动恢复。

|号与场景|执行和提交|R/A/B 与资金结果|本轮层级、退出及后续处理|
|---|---|---|---|
|01 正常非流式|实收完成 1，初结后交付|SUCCEEDED / SETTLED，退 H 扣 C|联合 RGLink/json，正常关闭，无 SSE 终点。|
|02 正常 SSE|实收 1，正文提交|SUCCEEDED / SETTLED，退 H 扣 C|联合 split、merge，各一次 DONE，字节归零。|
|03 同键同体|仅胜者执行并提交|胜者 SUCCEEDED / SETTLED，仅一份 C|联合 same100 三轮，其他均 409，无新增行。|
|04 用户预算不足|未发、未提交|无请求、尝试和新增账务|PG 模块 V15 末账户拒绝，前两层回滚。|
|05 竞争剩余额度|仅胜者有资格，尚未发送|胜者 RUNNING / RESERVED / HELD，仅一笔 H|PG 模块 V13，败者无残留。|
|06 Reserve 后崩溃|未发、未提交|RUNNING / RESERVED / HELD，留 H|子进程退出 17。ExpiredReservation 分段验证到期抢占可取消并释放，扫描归 G09。|
|07 BeginSend 后崩溃|试验未发包，持久状态不能证明未发|RUNNING / SENDING / HELD，留 H|子进程退出 17，同 ID 且再授权失败。G09 须核实，禁止重发或按 TTL 释放。|
|08 建连失败|GotConn 前确未发，未提交|FAILED / RELEASED，退 H，零成本|OwnerDialFailure、PolicyAndNoSend，实收 0，发送者凭据加明确免费证明。|
|09 收到后返回前断开|实收 1，可能执行，未提交|UNKNOWN / PENDING，留 H|联合 disconnect-before，502，G09 对账。|
|10 上游 429|实收 1，费用不明，未提交|UNKNOWN / PENDING，留 H|联合 429，无自动二发，G09 对账。|
|11 上游 5xx|实收 1，费用不明，未提交|UNKNOWN / PENDING，留 H|回环 500，未把状态码当成本证明，G09 对账。|
|12 仅 role 后异常|可能执行，无正文提交|UNKNOWN / PENDING，留 H|联合 role-fault，502、无 DONE，G09 对账。|
|13 首正文前取消|已开流，未提交|CANCELLED / PENDING，留 H|真实 H2 cancel-pre，上游退出，G09 核费。|
|14 首正文后取消|有实际内容，已提交|CANCELLED / PENDING，留 H|真实 H2 cancel-post，撤销单流，未补 DONE，G09 核费。|
|15 客户端停读|实收 1，已提交|CANCELLED / PENDING，留 H，并发 0|GateDrainPG/slow，兄弟流可用，已撤销上游。整连接停读另测，G09 核费。|
|16 超大 SSE|实收 1，首个超大帧未提交|UNKNOWN / PENDING，留 H|联合 oversize 及 V21，下游转义后超限另测，G09 核费。|
|17 Flush 失败|末次时已完成、已提交|SUCCEEDED / SETTLED，保留 C，记投递失败|联合 flush-json、flush-sse 注入末次错误。SSE 客户端仍可读到 1 个 DONE，禁止再补。|
|18 缺最终 usage|完成并提交|SUCCEEDED / PENDING，留 H，实扣为空|联合 missing、early，正常终点，保留非最终快照，G09 核费。|
|19 重复 usage|完成并提交|SUCCEEDED / SETTLED，退 H 仅扣一次 C|联合 confirmed 尾量两次仍 4 分录。down 回退则 UNKNOWN/PENDING、1 error。|
|20 完成与取消同到|按已确认事实排序，交付可失败|完成先到且有终量为 SUCCEEDED / SETTLED，退 H 扣 C|联合 after-open 与 JR02 屏障。取消先到见 13、14。已完成但缺量见 18。|
|21 结算事务失败|有终量，SSE 已提交|RUNNING / STREAMING / HELD，留 H|联合 dbfail 注入 LG099，保留供应商号，1 事件 2 分录，1 error 无 DONE，G09 核实。|
|22 结算提交不明|不可提前宣告成功|确认前可能 HELD 或已终结，重读原笔决定留 H 或认已扣|PG 模块 CommitUnknown，故障连接关闭、池槽归还、重放不重记。未确认交 G09。|
|23 多实例同请求|胜者实收完成 1，无下游|SUCCEEDED / SETTLED，退 H 扣 C|RGInstances 两池和 ProcessRace 跨进程分段验证，未做多机测试。|
|24 排空与活跃请求|实收 1，首帧已提交|SUCCEEDED / SETTLED，退 H 扣 C|GateDrainPG/drain 先关监听再结算，唯一 DONE，正常退出。强停残留归 G09。|

## 10. 测试执行证据

### 环境与正式命令

Apple M2、darwin/arm64、CGO_ENABLED=1、Go 1.27.3，go.mod 声明 1.26.0，另用本地 1.26.0 复跑核心探针。pgx/v5 5.12.0、decimal 1.4.0。`GOPROXY=off`、`GOFLAGS=-mod=readonly`。新建独占 PostgreSQL 16.16 集群，禁用 TCP，仅私有 Unix socket，语句和事务空闲上限各 15 秒。`TEST_DATABASE_URL` 指向本地 `gateway_ledger_test`，每例独立 schema 和运行角色，实际使用 001、002 与 runtime 授权。无生产库、外部模型或付费请求。

数量按“顶层 / 含父子测试的 PASS 行”统计，包含命令内重复轮次，不跨命令加总。非详细模式按包计。所有运行日志未见 SKIP 或 race 检测报告。无标签的 `./...` 不会自动覆盖带标签 PG 套件或 testdata 目录，已分别显式执行。

|正式命令|退出码|数量与说明|
|---|---:|---|
|`go vet ./...`|0|静态检查，无诊断|
|`make check`|0|普通、race 各 19 包，均用 -count=1，随后 vet|
|`make smoke`|0|1 / 4。live 200、未配置 ready 503、chat 404、SIGTERM 退出 0。无效地址和占用端口子进程按预期退出 1|
|`go test -count=1 -v ./...`|0|19 包，143 / 330|
|`make test-ledger`|0|41 / 193。实际调用 `go test -count=1 -timeout=2m -v -tags=ledger_integration ./test/integration/ledger`|
|`go test -race -v -tags=ledger_integration -count=3 -timeout=2m ./test/integration/ledger`|0|三轮 123 / 579，每轮 41 / 193|
|`go vet -tags=ledger_integration ./test/integration/ledger`|0|带标签检查|
|`go test -v -race -count=3 ./internal/store/...`|0|18 / 36|
|`go test -v -race -count=3 ./internal/pricing/...`|0|12 / 33|
|`go test -v -race -count=3 ./internal/provider/...`|0|3 包，90 / 276|
|`go test -v -race -count=3 ./internal/stream/...`|0|99 / 123|
|`go test -race -v -count=3 -timeout=120s ./internal/access/... ./internal/auth/... ./internal/domain/... ./internal/identity/... ./internal/ports/... ./internal/testprovider/... ./testdata/stream`|0|9 包，198 / 510|
|`go vet ./testdata/stream`|0|跨卡探针单独检查|
|`go test -run '^$' -bench '^BenchmarkSSE$' -benchmem -benchtime=250ms -cpu=1 -count=3 ./internal/stream/...`|0|15 个基准样本，按命令仅跑基准|

### 隔离副本执行记录

以下命令的 `L` 代表 `./test/integration/ledger`。所列临时测试均仅在仓库外执行。前六项是独立主试验，后续为旧断言、工具链兼容和检查，不混入主样本。

```sh
L=./test/integration/ledger
go test -race -v -tags=ledger_integration -count=1 -timeout=2m -run '^TestGateJR04$' "$L"
go test -race -v -tags=ledger_integration -count=10 -timeout=2m -run '^TestGatePending$' "$L"
go test -tags=ledger_integration -race -v -count=20 -timeout=120s -run '^TestGateLatePhysical$' "$L"
go test -tags=ledger_integration -race -v -count=3 -timeout=120s -run '^TestRG(Link|Wire|Drain|Instances|Crash)$' "$L"
go test -race -count=3 -v -timeout=90s -tags=ledger_integration -run '^TestGateDrainPG$' "$L"
go test -race -count=1 -v -timeout=45s -run '^TestGateDefault$' ./internal/provider/openai
go test -race -tags=ledger_integration -run '^TestRGMinimum$' -count=1 -timeout=90s -v "$L"
GOTOOLCHAIN=go1.26.0 go test -race -count=1 -tags=ledger_integration -v -timeout=2m -run '^TestGate(JR04|Pending)$' "$L"
go vet -tags=ledger_integration "$L"
go vet -tags=ledger_integration "$L" ./internal/provider/openai
```

|命令对应的试验|退出码|数量与解释|
|---|---:|---|
|GateJR04|首次 1，复跑 0|临时探针首次编译有未使用的 context 导入，未运行测试。仅去掉该临时导入，1 / 81 通过。|
|GatePending|0|10 / 150，其中 140 个子场景。|
|GateLatePhysical|0|20 / 20，真实回环正费用延迟到达。|
|RGLink、RGWire、RGDrain、RGInstances、RGCrash|0|15 / 90。每轮 15 个 Link 分支、8 个 Wire 分支、2 个崩溃阶段、双池和排空。崩溃子进程预期退出 17。|
|GateDrainPG|0|3 / 9，慢读和排空各 3 次。|
|GateDefault|0|1 / 1，残缺 JSON 默认期限。|
|RGMinimum 原样重放|**1**|1 个父测试、2 个子项。old-failure 通过，late-proof 在旧普通 Finish 断言失败，父项随之失败。未修改原断言。处置见第 4 章。|
|Go 1.26.0 兼容复跑|0|2 / 96，另有 341 次四组对账全零。|
|隔离副本两条 vet|各 0|含新增临时探针，均无诊断。|

### 独立资金试验复跑材料

下方三个代码块为本轮资金探针的 gofmt 排版版。历史最小探针见[上一轮第八章](G05-G07-regression.md)。联合 H2 和运行时辅助探针仅在隔离目录运行，未加入仓库测试集。下列提取命令只针对三组资金探针，不会在原工作树添加测试。先从上述完整基线的仓库根运行，另备仅供测试的本机 PG16 和对应 `TEST_DATABASE_URL`。保留相同的合成输入和 001/002 迁移环境。

```sh
replica=$(mktemp -d)
git ls-files --cached --others --exclude-standard -z | tar -cf - --null -T - | tar -xf - -C "$replica"
python3 - "$replica" <<'PY'
from pathlib import Path
import re, sys
root = Path(sys.argv[1])
doc = (root / 'reports/G05-G07-regression-r2.md').read_text()
parts = re.findall(r'^<!-- probe: (\w+) -->\n```go\n(.*?)^```$', doc, re.M | re.S)
assert [n for n, _ in parts] == ['gate3', 'proof3', 'phys3']
for name, code in parts:
    with (root / 'test/integration/ledger' / (name + '_test.go')).open('x') as f:
        f.write(code)
PY
(cd "$replica" && go test -race -v -tags=ledger_integration -count=1 -timeout=2m -run '^TestGate(JR04|Pending|LatePhysical)$' ./test/integration/ledger)
```

单次提取复跑覆盖每种竞争顺序 40 次、补证 14 个子例和 1 次实收补证。要复现主试验完整重复次数，在副本中分别执行上面命令表的前三条。

<details>
<summary>JR-04 双连接、锁序、发送和补差 · gate3_test.go</summary>

<!-- probe: gate3 -->
```go
//go:build ledger_integration

package ledger_test

import (
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
	"sync/atomic"
	"testing"
)

type gateSide struct {
	l    *store.Ledger
	pool *pgxpool.Pool
	pid  int32
}

func gateConnect(t *testing.T, db *database) gateSide {
	cfg := db.pool.Config()
	cfg.MaxConns = 1
	p, e := pgxpool.NewWithConfig(db.ctx, cfg)
	check(t, e)
	t.Cleanup(p.Close)
	var pid int32
	check(t, p.QueryRow(db.ctx, "select pg_backend_pid()").Scan(&pid))
	return gateSide{store.New(p, identity.NewID), p, pid}
}
func gateStart(t *testing.T) (*database, gateSide, gateSide, domain.Reservation, domain.Lease) {
	db, _, r := fixture(t, 12000000)
	x, y := gateConnect(t, db), gateConnect(t, db)
	if x.pid == y.pid {
		t.Fatal("same backend")
	}
	r.Candidate.Model = "fake-text-a"
	r.Candidate.Deployment = "r2"
	r.Candidate.Features.Text = true
	k, e := x.l.Reserve(db.ctx, r)
	check(t, e)
	v, e := y.l.GetRequest(db.ctx, k.Principal, k.RequestID)
	check(t, e)
	if len(v.Attempts) != 1 || v.Attempts[0].Status != domain.Reserved || v.Attempts[0].Billing.Status != domain.Held {
		t.Fatal("stale snapshot invalid")
	}
	gateAssert(t, db, x, k, "RUNNING", "RESERVED", "HELD", 8000000, 0, 1, 1, 0)
	return db, x, y, r, k
}
func gateAssert(t *testing.T, db *database, x gateSide, k domain.Lease, req, attempt, bill string, h, c, active, events, releases int64) {
	t.Helper()
	v, e := x.l.GetRequest(db.ctx, k.Principal, k.RequestID)
	check(t, e)
	if len(v.Attempts) != 1 || string(v.Status) != req || string(v.Attempts[0].Status) != attempt || string(v.Attempts[0].Billing.Status) != bill || v.Attempts[0].ID != k.AttemptID {
		t.Fatal("unexpected state", v.Status, v.Attempts)
	}
	amt := v.Attempts[0].Billing.ChargedNanos
	if (amt != nil) != (bill == "SETTLED") || amt != nil && int64(*amt) != c {
		t.Fatal("visible amount")
	}
	var matches int
	decr := int64(0)
	if h == 0 {
		decr = 1
	}
	check(t, db.admin.QueryRow(db.ctx, `select count(*) from budget_accounts b join
 (select account_id, sum(held_delta_nanos) fh,sum(spent_delta_nanos) fc,
 count(*) filter (where held_delta_nanos<0) drops,count(*) n from budget_postings group by account_id) j using(account_id)
 where b.held_nanos=$1 and b.spent_nanos=$2 and j.fh=b.held_nanos and j.fc=b.spent_nanos and j.n=$3 and j.drops=$4`, h, c, events, decr).Scan(&matches))
	if matches != 3 {
		t.Fatal("layers or deltas", matches)
	}
	db.assert(t, "select steps_used,attempts_used,current_parallel from tasks", 1, 1, active)
	db.assert(t, "select count(*) from outbox where event_kind='RELEASED'", releases)
	db.counts(t, 1, 1, events, events*3)
	db.healthy(t)
}
func gateQueue(t *testing.T, db *database, a, b gateSide, first, second func() error) (error, error) {
	t.Helper()
	db.exec(t, "begin; select task_id from tasks for update")
	wait := func(pid, prior int32) {
		for {
			var ok bool
			check(t, db.admin.QueryRow(db.ctx, "select $1::int=any(pg_blocking_pids($2::int))", prior, pid).Scan(&ok))
			if ok {
				return
			}
		}
	}
	ca, cb := make(chan error, 1), make(chan error, 1)
	go func() { ca <- first() }()
	wait(a.pid, int32(db.admin.PgConn().PID()))
	go func() { cb <- second() }()
	wait(b.pid, a.pid)
	db.exec(t, "commit")
	return <-ca, <-cb
}
func gateDenied(t *testing.T, e error) {
	t.Helper()
	if !errors.Is(e, domain.ErrInvalidTransition) && !errors.Is(e, domain.ErrInvalidEvidence) {
		t.Fatalf("expected denial got %v", e)
	}
}
func TestGateJR04(t *testing.T) {
	for _, order := range []string{"send", "release"} {
		for i := 0; i < 40; i++ {
			t.Run(fmt.Sprintf("%s-%02d", order, i), func(t *testing.T) {
				db, x, y, r, k := gateStart(t)
				ctx := db.ctx
				negative := domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
				f := domain.Outcome{Lease: k, Status: domain.AttemptFailed, RequestStatus: domain.RequestFailed, Reason: domain.Unavailable, Evidence: negative}
				cc := f
				cc.Status = domain.AttemptCancelled
				cc.RequestStatus = domain.RequestCancelled
				cc.CancelRequested = true
				fallback := f
				fallback.RequestStatus = domain.Running
				list := []domain.Outcome{f, cc}
				if i%2 == 1 {
					list[0], list[1] = list[1], list[0]
				}
				finished := make(chan testprovider.Evidence, 2)
				var received, completed atomic.Int32
				server, e := testprovider.Start(testprovider.Config{Seed: 804, Events: 3, Observe: func(ev testprovider.Evidence) {
					if ev.Outcome == "received" {
						received.Add(1)
					} else {
						if ev.Outcome == "complete" {
							completed.Add(1)
						}
						finished <- ev
					}
				}})
				check(t, e)
				defer server.Close()
				c := r.Candidate
				up, e := openai.New(openai.Config{Endpoint: server.URL + "/v1/chat/completions", Provider: c.Provider, Deployment: c.Deployment, Alias: "text", Model: c.Model, APIKey: id(868)})
				check(t, e)
				defer up.CloseIdleConnections()
				in := domain.Intent{Request: r.Request, Model: "text", Required: domain.Capabilities{Text: true}, MaxCompletionTokens: 500, Messages: []domain.Message{{Role: domain.User, Content: "x"}}}
				check(t, up.Validate(in, c))
				send := func() error {
					p, err := x.l.BeginSendWithPermit(ctx, k)
					if (err == nil) != (p != nil) {
						return errors.New("permit mismatch")
					}
					return err
				}
				if order == "release" {
					old := list[0]
					a, b := gateQueue(t, db, y, x, func() error { return y.l.Finish(ctx, old) }, send)
					check(t, a)
					gateDenied(t, b)
					gateDenied(t, send())
					gateDenied(t, x.l.BeginSend(ctx, k))
					check(t, y.l.Finish(ctx, old))
					gateAssert(t, db, x, k, string(old.RequestStatus), string(old.Status), "RELEASED", 0, 0, 0, 2, 1)
					if server.Received() != 0 || received.Load() != 0 || completed.Load() != 0 {
						t.Fatal("physical call after release")
					}
					t.Logf("reverse pid=%d/%d status=%s phys=0 complete=0 H=0 C=0 postings=6 parallel=0", x.pid, y.pid, old.Status)
					return
				}
				// The old actor has read RESERVED. Only release it after a complete model response.
				ready := make(chan struct{})
				abandon := make(chan struct{})
				defer close(abandon)
				ack := make(chan []error, 1)
				go func() {
					select {
					case <-abandon:
						return
					case <-ctx.Done():
						return
					case <-ready:
					}
					results := []error{}
					for _, old := range append(list, fallback) {
						results = append(results, y.l.Finish(ctx, old), y.l.FinishAfterSend(ctx, old))
					}
					half := f
					half.Evidence.Cost = domain.CostUnknown
					results = append(results, y.l.Finish(ctx, half))
					half.Evidence = domain.Evidence{Cost: domain.NoCharge}
					results = append(results, y.l.Finish(ctx, half), y.l.ReleaseExpiredReservation(ctx, k))
					ack <- results
				}()
				if i%4 < 2 {
					check(t, send())
				} else {
					check(t, x.l.BeginSend(ctx, k))
				}
				at := domain.Attempt{Lease: k, Candidate: c}
				st, e := up.Open(ctx, at, in)
				check(t, e)
				var ends, usages, words int
				check(t, ports.ReadStream(ctx, at, st, nil, func(ev domain.Event) error {
					switch ev.Kind {
					case domain.End:
						ends++
					case domain.UsageEvent:
						usages++
					case domain.TextDelta:
						if len(ev.Text) > 0 {
							words++
						}
					}
					return nil
				}))
				rec := st.(openai.ReceiptStream).Receipt()
				select {
				case ev := <-finished:
					if ev.Number != 1 || ev.Sent != 1 || ev.Outcome != "complete" || ev.FinishedAt.IsZero() {
						t.Fatal("missing provider completion")
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if received.Load() != 1 || server.Received() != 1 || completed.Load() != 1 || words != 1 || ends != 1 || usages != 1 || rec.ProviderRequestID != "fake-1" || !rec.Complete || !rec.UsageFinal || rec.Evidence.Execution != domain.Executed || rec.Evidence.Usage == nil || *rec.Evidence.Usage != (domain.Usage{PromptTokens: 1, CompletionTokens: 3, TotalTokens: 4}) {
					t.Fatal("missing execution")
				}
				price, e := pricing.Cost(c.Price, *rec.Evidence.Usage)
				check(t, e)
				if price != 26000 {
					t.Fatal("bad price")
				}
				bind := i%8 < 4
				if bind {
					check(t, x.l.BindProviderRequest(ctx, k, rec.ProviderRequestID))
				}
				close(ready)
				attempts := <-ack
				for _, e := range attempts {
					gateDenied(t, e)
				}
				gateAssert(t, db, x, k, "RUNNING", "SENDING", "HELD", 8000000, 0, 1, 1, 0)
				o := domain.Outcome{Lease: k, Status: domain.AttemptSucceeded, RequestStatus: domain.RequestSucceeded, ProviderRequestID: rec.ProviderRequestID, Evidence: rec.Evidence}
				o.Evidence.Cost = domain.VerifiedUsage
				o.Evidence.Amount = &price
				check(t, x.l.Finish(ctx, o))
				check(t, y.l.Finish(ctx, o))
				gateAssert(t, db, y, k, "SUCCEEDED", "SUCCEEDED", "SETTLED", 0, 26000, 0, 2, 0)
				bill := func(rev, amt int64) error {
					return y.l.ApplyBill(ctx, k, store.Bill{ProviderRef: c.Provider, ProviderRequestID: rec.ProviderRequestID, Line: "revision", Revision: rev, Amount: domain.Nanos(amt)})
				}
				check(t, bill(2, 31000))
				gateAssert(t, db, x, k, "SUCCEEDED", "SUCCEEDED", "SETTLED", 0, 31000, 0, 3, 0)
				check(t, bill(4, 29000))
				for range 2 {
					check(t, bill(3, 90000))
					check(t, bill(1, 0))
					check(t, bill(4, 29000))
					check(t, x.l.Finish(ctx, o))
					gateDenied(t, y.l.Finish(ctx, f))
					gateDenied(t, y.l.Finish(ctx, cc))
				}
				gateDenied(t, bill(4, 30000))
				gateDenied(t, send())
				gateAssert(t, db, x, k, "SUCCEEDED", "SUCCEEDED", "SETTLED", 0, 29000, 0, 4, 0)
				db.assert(t, "select count(*) from attempts where provider_request_id='fake-1' and bill_revision=4 and charged_nanos=29000", 1)
				db.assert(t, "select count(*) filter(where spent_delta_nanos=5000),count(*) filter(where spent_delta_nanos=-2000) from budget_postings", 3, 3)
				if server.Received() != 1 || completed.Load() != 1 {
					t.Fatal("duplicate execution")
				}
				t.Logf("forward pid=%d/%d first=%s earlyID=%v phys=1 complete=1 denials=%d usage=1+3 H=8000000->0 C=26000->31000->29000 postings=12 parallel=0", x.pid, y.pid, list[0].Status, bind, len(attempts))
			})
		}
	}
}
```

</details>

<details>
<summary>取消后补证与并发账单 · proof3_test.go</summary>

<!-- probe: proof3 -->
```go
//go:build ledger_integration

package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	"testing"
)

func TestGatePending(t *testing.T) {
	modes := []string{"verified", "zero", "positive", "unknown", "wrong", "contradictions", "replay", "proof-first", "bill-first", "late-usage", "late-execution", "late-stream", "sender", "late-lookup"}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			db, x, y, r, k := gateStart(t)
			ctx := db.ctx
			permit, e := x.l.BeginSendWithPermit(ctx, k)
			check(t, e)
			corr := "ack-20"
			if mode == "verified" || mode == "sender" {
				corr = ""
			} else {
				check(t, x.l.BindProviderRequest(ctx, k, corr))
			}
			o := domain.Outcome{Lease: k, Status: domain.AttemptCancelled, RequestStatus: domain.RequestCancelled, CancelRequested: true, ProviderRequestID: corr, Evidence: domain.Evidence{Execution: domain.PossiblySent}}
			u := domain.Usage{PromptTokens: 1, CompletionTokens: 3, TotalTokens: 4}
			switch mode {
			case "late-usage":
				o.Evidence.Usage = &u
			case "zero", "positive", "late-execution":
				o.Evidence.Execution = domain.Executed
			case "late-stream":
				check(t, x.l.MarkStreaming(ctx, k))
				o.Committed = true
			}
			check(t, x.l.Finish(ctx, o))
			check(t, y.l.Finish(ctx, o))
			pending := func() { gateAssert(t, db, x, k, "CANCELLED", "CANCELLED", "PENDING", 8000000, 0, 0, 2, 0) }
			pending()
			proof := store.NoChargeProof{ID: domain.EventID(id(409)), Lease: k, ProviderRef: r.Candidate.Provider, ProviderRequestID: corr, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
			free := o
			free.Evidence = proof.Evidence
			gateDenied(t, y.l.Finish(ctx, free))
			gateDenied(t, y.l.FinishAfterSend(ctx, free))
			resolve := func(p store.NoChargeProof) error {
				r := store.NewNoChargeResolver(y.pool, identity.NewID, func(c context.Context, key domain.EventID) (store.NoChargeProof, error) {
					if _, ok := c.Deadline(); !ok || key != proof.ID {
						return store.NoChargeProof{}, errors.New("unbounded or wrong lookup")
					}
					return p, nil
				})
				return r.ResolveNoCharge(ctx, k, proof.ID)
			}
			bill := func(amount int64) error {
				return x.l.ApplyBill(ctx, k, store.Bill{ProviderRef: proof.ProviderRef, ProviderRequestID: corr, Amount: domain.Nanos(amount), Revision: 3, Line: "charge-3"})
			}
			released := func() { gateAssert(t, db, y, k, "CANCELLED", "CANCELLED", "RELEASED", 0, 0, 0, 3, 1) }
			charged := func(c int64) { gateAssert(t, db, y, k, "CANCELLED", "CANCELLED", "SETTLED", 0, c, 0, 3, 0) }
			switch mode {
			case "verified":
				x.pool.Close()
				check(t, resolve(proof))
				check(t, resolve(proof))
				released()
				db.assert(t, "select count(*) from attempts where finish_meta->>'no_charge_proof_id'='"+string(proof.ID)+"'", 1)
			case "sender":
				for range 3 {
					check(t, permit.Finish(ctx, free))
				}
				released()
			case "zero":
				for range 3 {
					check(t, bill(0))
				}
				charged(0)
				gateDenied(t, resolve(proof))
				charged(0)
			case "positive":
				actual := o
				actual.Evidence = domain.Evidence{Execution: domain.Executed, Cost: domain.VerifiedUsage, Usage: &u, Amount: new(domain.Nanos(26000))}
				for range 3 {
					check(t, x.l.Finish(ctx, actual))
				}
				charged(26000)
				gateDenied(t, resolve(proof))
			case "unknown":
				fail := errors.New("no authoritative record")
				missing := store.NewNoChargeResolver(y.pool, identity.NewID, func(context.Context, domain.EventID) (store.NoChargeProof, error) { return store.NoChargeProof{}, fail })
				if !errors.Is(missing.ResolveNoCharge(ctx, k, proof.ID), fail) {
					t.Fatal("missing evidence not propagated")
				}
				half := proof
				half.Evidence.Cost = domain.CostUnknown
				gateDenied(t, resolve(half))
				check(t, x.l.Finish(ctx, o))
				pending()
			case "wrong":
				for i := 0; i < 13; i++ {
					v := proof
					switch i {
					case 0:
						v.ID = domain.EventID(id(707))
					case 1:
						v.Lease.Principal.Tenant = domain.TenantID(id(707))
					case 2:
						v.Lease.Principal.Project = domain.ProjectID(id(707))
					case 3:
						v.Lease.Principal.ID = domain.PrincipalID(id(707))
					case 4:
						v.Lease.RequestID = domain.RequestID(id(707))
					case 5:
						v.Lease.AttemptID = domain.AttemptID(id(707))
					case 6:
						v.Lease.Number++
					case 7:
						v.Lease.ReservedNanos--
					case 8:
						v.Lease.PriceVersion = "p2"
					case 9:
						v.Lease.Deadline = v.Lease.Deadline.Add(1)
					case 10:
						v.ProviderRef = "account-b"
					case 11:
						v.ProviderRequestID = "wrong"
					case 12:
						v.ProviderRequestID = ""
					}
					gateDenied(t, resolve(v))
					pending()
				}
			case "contradictions":
				for _, fact := range []domain.Evidence{{Execution: domain.Executed, Cost: domain.NoCharge}, {Execution: domain.NotExecuted, Cost: domain.NoCharge, Usage: &u}, {Execution: domain.NotExecuted, Cost: domain.NoCharge, Amount: new(domain.Nanos(1))}, {Execution: domain.NotExecuted, Cost: domain.VerifiedBill, Amount: new(domain.Nanos)}} {
					p := proof
					p.Evidence = fact
					gateDenied(t, resolve(p))
					pending()
				}
			case "replay":
				for _, e := range parallel(12, func(i int) error {
					use := y.pool
					if i%2 == 1 {
						use = x.pool
					}
					return store.NewNoChargeResolver(use, identity.NewID, func(context.Context, domain.EventID) (store.NoChargeProof, error) { return proof, nil }).ResolveNoCharge(ctx, k, proof.ID)
				}) {
					check(t, e)
				}
				check(t, x.l.Finish(ctx, o))
				released()
			case "proof-first", "bill-first":
				no := func() error { return resolve(proof) }
				yes := func() error { return bill(27000) }
				if mode == "proof-first" {
					a, b := gateQueue(t, db, y, x, no, yes)
					check(t, a)
					gateDenied(t, b)
					gateDenied(t, yes())
					check(t, no())
					released()
				} else {
					a, b := gateQueue(t, db, x, y, yes, no)
					check(t, a)
					gateDenied(t, b)
					gateDenied(t, no())
					check(t, yes())
					charged(27000)
				}
			case "late-usage", "late-execution", "late-stream":
				gateDenied(t, permit.Finish(ctx, free))
				gateDenied(t, resolve(proof))
				pending()
				check(t, bill(26000))
				charged(26000)
			case "late-lookup":
				acquired, release := make(chan struct{}), make(chan struct{})
				r := store.NewNoChargeResolver(y.pool, identity.NewID, func(c context.Context, key domain.EventID) (store.NoChargeProof, error) {
					close(acquired)
					select {
					case <-release:
						return proof, nil
					case <-c.Done():
						return store.NoChargeProof{}, c.Err()
					}
				})
				ret := make(chan error, 1)
				go func() { ret <- r.ResolveNoCharge(ctx, k, proof.ID) }()
				select {
				case <-acquired:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if y.pool.Stat().AcquiredConns() != 0 {
					t.Error("query held a connection")
				}
				check(t, bill(26000))
				close(release)
				gateDenied(t, <-ret)
				charged(26000)
			default:
				t.Fatal("unknown case")
			}
			var status string
			var held, spent, par, posts int64
			check(t, db.admin.QueryRow(ctx, "select billing_status, (select max(held_nanos) from budget_accounts),(select max(spent_nanos) from budget_accounts),(select current_parallel from tasks),(select count(*) from budget_postings) from attempts").Scan(&status, &held, &spent, &par, &posts))
			if par != 0 {
				t.Fatal("slot count")
			}
			t.Log(fmt.Sprintf("proof=%s B=%s held=%d spent=%d parallel=%d postings=%d", mode, status, held, spent, par, posts))
		})
	}
}
```

</details>

<details>
<summary>真实回环执行与取消后正费用 · phys3_test.go</summary>

<!-- probe: phys3 -->
```go
//go:build ledger_integration

package ledger_test

import (
	"context"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	"github.com/luzhuzai/l-ai-gateway/internal/testprovider"
	"sync/atomic"
	"testing"
)

func TestGateLatePhysical(t *testing.T) {
	db, x, y, r, k := gateStart(t)
	ctx := db.ctx
	permit, e := x.l.BeginSendWithPermit(ctx, k)
	check(t, e)
	finished := make(chan testprovider.Evidence, 2)
	var received, completed atomic.Int32
	server, e := testprovider.Start(testprovider.Config{Seed: 804, Events: 3, Observe: func(ev testprovider.Evidence) {
		if ev.Outcome == "received" {
			received.Add(1)
		} else {
			if ev.Outcome == "complete" {
				completed.Add(1)
			}
			finished <- ev
		}
	}})
	check(t, e)
	defer server.Close()
	c := r.Candidate
	up, e := openai.New(openai.Config{Endpoint: server.URL + "/v1/chat/completions", Provider: c.Provider, Deployment: c.Deployment, Alias: "text", Model: c.Model, APIKey: id(868)})
	check(t, e)
	defer up.CloseIdleConnections()
	in := domain.Intent{Request: r.Request, Model: "text", Required: domain.Capabilities{Text: true}, MaxCompletionTokens: 500, Messages: []domain.Message{{Role: domain.User, Content: "x"}}}
	check(t, up.Validate(in, c))

	at := domain.Attempt{Lease: k, Candidate: c}
	st, e := up.Open(ctx, at, in)
	check(t, e)
	var ends, usages, words int
	check(t, ports.ReadStream(ctx, at, st, nil, func(ev domain.Event) error {
		switch ev.Kind {
		case domain.End:
			ends++
		case domain.UsageEvent:
			usages++
		case domain.TextDelta:
			if len(ev.Text) > 0 {
				words++
			}
		}
		return nil
	}))
	rec := st.(openai.ReceiptStream).Receipt()
	select {
	case ev := <-finished:
		if ev.Number != 1 || ev.Sent != 1 || ev.Outcome != "complete" || ev.FinishedAt.IsZero() {
			t.Fatal("missing provider completion")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if received.Load() != 1 || server.Received() != 1 || completed.Load() != 1 || words != 1 || ends != 1 || usages != 1 || rec.ProviderRequestID != "fake-1" || !rec.Complete || !rec.UsageFinal || rec.Evidence.Execution != domain.Executed || rec.Evidence.Usage == nil || *rec.Evidence.Usage != (domain.Usage{PromptTokens: 1, CompletionTokens: 3, TotalTokens: 4}) {
		t.Fatal("missing execution")
	}
	price, e := pricing.Cost(c.Price, *rec.Evidence.Usage)
	check(t, e)
	if price != 26000 {
		t.Fatal("bad price")
	}

	check(t, x.l.BindProviderRequest(ctx, k, rec.ProviderRequestID))

	o := domain.Outcome{Lease: k, Status: domain.AttemptCancelled, RequestStatus: domain.RequestCancelled, CancelRequested: true, ProviderRequestID: rec.ProviderRequestID, Evidence: domain.Evidence{Execution: domain.Executed}}
	check(t, x.l.Finish(ctx, o))
	gateAssert(t, db, x, k, "CANCELLED", "CANCELLED", "PENDING", 8000000, 0, 0, 2, 0)
	proof := store.NoChargeProof{ID: domain.EventID(id(409)), Lease: k, ProviderRef: r.Candidate.Provider, ProviderRequestID: rec.ProviderRequestID, Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
	free := o
	free.Evidence = proof.Evidence
	res := store.NewNoChargeResolver(y.pool, identity.NewID, func(context.Context, domain.EventID) (store.NoChargeProof, error) { return proof, nil })
	gateDenied(t, res.ResolveNoCharge(ctx, k, proof.ID))
	gateDenied(t, permit.Finish(ctx, free))
	gateDenied(t, y.l.Finish(ctx, free))
	gateAssert(t, db, y, k, "CANCELLED", "CANCELLED", "PENDING", 8000000, 0, 0, 2, 0)
	o.Evidence = rec.Evidence
	o.Evidence.Cost = domain.VerifiedUsage
	o.Evidence.Amount = &price
	check(t, y.l.Finish(ctx, o))
	check(t, x.l.Finish(ctx, o))
	gateAssert(t, db, y, k, "CANCELLED", "CANCELLED", "SETTLED", 0, 26000, 0, 3, 0)
	t.Log("physical=1 complete=1 finalUsage=1+3 amount=26000 cancelled=1 release=0")
}
```

</details>

**复跑材料自检。** 在另一份新副本执行本节的提取命令及单次 `go test`，退出 0，3 / 97，跳过 0，四组对账 345 次全零。未计入独立主样本。`initdb`、`pg_ctl start`、`createdb`、`psql` 环境检查和 `pg_ctl stop` 均成功。复跑沿用该隔离集群重新启停，退出 0。最后查询残留测试 schema、角色、该库其他连接、数据库死锁计数均为 0。

## 11. 剩余风险

|归属|仍需控制的行为|本轮判定|
|---|---|---|
|G09、G12 · JR-07 · P2|切换间隙进程消失，前次已释放、请求 RUNNING、没有在途尝试。只扫描 HELD/PENDING 会漏掉。需覆盖无后继关闭和后继预占争用。|尚未完整修复。G08 卡限定一次尝试，失败时直接终结请求，不进入后备间隙。启用切换前必须另验。|
|G08 · JR-10 · P3|只传 ports.Sink 会丢失主动 Close。构造成功即保留具体 Sink 或绑定清理函数，所有返回路径清理，包括交付前失败。|尚未完整修复。当前已有可用清理方法，预演中已验证回收。工厂装配留给 G08。|
|G08 · 发送、完成与交付|每尝试只选一次授权。需要报告确证未发送时选 BeginSendWithPermit 并仅由获权执行者持有。保留原 ReceiptStream。用独立有界上下文持久化，成功终点最后写，失败只补交付事实。|当前具体类型足以装配。只持有窄公共接口会丢失额外能力。旧 FinishAfterSend 不具有免费释放权。|
|G09 · 证明和补账|可信查询由独立组件注入，必须认证记录和尝试绑定。不得把请求参数、过期观察、缺账单或超时当作证明。已释放后冲突账单会被拒，需保留冲突并人工复核。|本轮验证本地受信查询边界，未接真实证明源、恢复 worker 或生产账单。未确认费用继续冻结。|
|集成与部署|基线含未提交文件。只交 HEAD、遗漏 002、遗漏未跟踪代码或让修前写者继续运行，均不具备本轮验证过的行为。|按第 1 章核对完整快照。切换版本前排空旧写者，不以混合版本外推本次结果。|
|后续验收|默认准入限额下的过载、正式 POST/GET 与日志、真实供应商、跨机部署、生产容量和 LQUIC/UDP 仍需相应阶段取证。|未启动 G08，未运行尚未交付的 make e2e-h2、G09 自动恢复、G13 或 G15。未把这些未来能力计为已通过。|

本轮未发现新的 G05–G07 资金阻塞、重复授权、重复实扣或确定性泄漏。如发现明确正费用被错误释放、同一尝试二次实际生成、未知费用自动归零、取消补证二次扣并发或已提交后生成第二个成功终点，应立即改判 BLOCK。对账结果为零不会豁免。

## 12. G08 最终准入结论

**技术准入 GO，仅适用于第 1 章的 M1 单候选、单尝试快照。** 原 3 项 P0 与 14 项 P1 在本轮范围内全部验证修复。JR-04 实收与账务相符，RG-02 可通过独立受信来源补证，原文缺口已补齐。V12–V21、百路同键、实际取消、背压、整连接阻塞、资源归还和三轮 PG race 均有独立复核。两项部分修复见第 11 章，均有明确适用边界。此结论不包含 G08 自身 V22–V24 的正式验收或生产发布。

### G03–G07 正式验收状态

|卡|脚本状态|正式验收|本轮技术证据|
|---|---|---|---|
|G03|可开始|未验收|回环接收、完成、故障和取消已用于实测。|
|G04|可开始|未验收|认证入口、解析、TLS/H2 与连接排空回归通过。|
|G05|可开始|未验收|V12–V15 和独立资金验证通过。|
|G06|可开始|未验收|V16–V18 通过，专项 5 项原文已核实。|
|G07|可开始|未验收|V19–V21 通过，专项 4 项原文已核实。|

**当前执行状态仍为等待。** `python3 tools/plan.py status` 仅列 G01、G02 已验收，G08 仍等待 G03、G04、G05、G06、G07。`git diff --check` 退出 0，新增报告单独检查无空白诊断。结束时与初始 `git status --short --untracked-files=all` 比较，唯一增量为本报告，原有 177 文件摘要未变。未执行 accept、未改 progress、未启动 G08。
