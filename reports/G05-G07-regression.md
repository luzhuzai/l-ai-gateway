# G05–G07 独立联合回归与 G08 开发准入评估

2026-12-19 · M1 · 本地工作树 · 独立验证

## 第一章　执行摘要

**技术准入 NO_GO。** 在真实 PostgreSQL 16 和回环模拟供应商上，重复三次出现同一资金错误。发送者已取得许可，供应商收到一次请求并返回完整 JSON，供应商请求号也已落库。此时，另一终结者依据旧的 RESERVED 观察提交 FAILED 和免费证据，账本仍把三层冻结全部释放。应入账的每层 26,000 纳美元无法再通过正常用量或账单入口入账。四组内部对账全为零。**这是 JR-04 的剩余路径，须在 G08 准入前处理。** 触发需要内部第二个终结者误用旧证据，正常单终结者联测未见此错误。

|对象|独立判断|决定性证据|
|---|---|---|
|G05|**BLOCK**|V12–V15、跨进程争用、提交故障通过。旧失败回执仍能解除 SENDING。另有一项取消补证行为回归|
|G06|**NEED_EVIDENCE**|V16–V18 和可识别的 5 项专项问题实测通过。缺专项原文，不能确认问题全集|
|G07|**NEED_EVIDENCE**|V19–V21 和可识别的 4 项专项问题实测通过。缺专项原文，修前未跟踪源码也无法完整还原|
|任务脚本|**未解锁**|仅 G01、G02 已验收。G03 至 G07 均为“可开始”，G08 等待五卡。另有技术阻塞，补登记不能消除它|

### 1.1 统计口径

按来源编号计数，保留同一根因在不同报告的独立编号。可识别 **25 项**，其中专项 6 + 5 + 4，联合 10。等级为 P0 三项、P1 十四项、P2 七项、P3 一项。修复报告对这 25 项均有处理或范围说明。以原编号计，**22 项 VERIFIED_FIXED，3 项 PARTIALLY_FIXED**（JR-04、07、10）。新增 **1 项 REGRESSION**，即 RG-02。合计有 4 个待办编号，其中 1 个 P1 阻塞。RG-01 是 JR-04 的复现编号，不再计入新增。未独立确认其他新 P0、P1。

缺证另按材料计 **2 份专项原文，涉及 9 个已知编号**。这 9 项均有代码和回归证据，无法从缺失的原文排除其他条目。已知编号中没有完全缺乏技术证据的条目。未将原文缺失算成 9 个代码缺陷，也未假定全部原始问题只有 25 项。

### 1.2 基线、材料与实际整合状态

- 分支 `main`，HEAD 及本地 `origin/main` 均为 `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6`。历史共 8 条，最新为 G05，前两项实现为 G04 `35432ae`、G03 `845af55`。仅一个工作树，无暂存差异、未合并索引或可见未并入分支。未访问远端确认未抓取的提交。
- 开始时 29 个跟踪文件修改，839 行增加、136 行删除。另有 48 个未跟踪文件，含 38 个 Go 文件。`internal/provider` 18 个、`internal/stream` 12 个、store 回执 2 个、实库测试 5 个、测试数据及跨卡测试 5 个、迁移 1 个、报告 5 个。只取 HEAD 会丢掉 G06、G07 和部分 G05 修复。所有本次测试都指明使用当前文件或单列的对照组。
- 源树共 170 个受测文件。按 `git ls-files --cached --others --exclude-standard -z -- . ':(exclude)reports/G05-G07-regression.md' | xargs -0 shasum -a 256 | shasum -a 256` 得 `078edccdfad9e519d3be2cf699b896b38dc68be23236f2a44ea86693dd94aaa8`。临时副本加入验证程序前摘要相同。原联合评审摘要为 `e8e50887…8dd1`。三个修复报告均指向同一 HEAD 下的未提交状态。
- G05 可定位 `finish.go a49e6ba7`、新回执、`002_ledger_guards.sql afc4831f` 和实库套件。修前局部摘要 `a3e0f935…` 来自报告，HEAD 与修前脏树并不完全相同。G06 找到原始 provider 副本，复算 `7bc5224b…46bd`，补丁 `90a2ab57…63c2` 反向检查通过，当前 `receipt.go 837a1084`。G07 报告修前全树摘要与联合原文一致，现 `buffer/http/sink/wire.go` 分别为 `74282cdf/3858d453/73be7e46/b25a9b6d`，另核到 G02 `resume.go 7dec3ebc` 与 G04 `tcp/server.go`。上述为 SHA-256 前缀。已核实三个模块修复代码在场，不能仅凭 Git 归属未提交行或还原每一步。
- 核对 AGENTS、README、docs 下 architecture、routing、api、ledger、agent-runtime、operations、benchmark、codex、状态 ADR，contracts 下 openapi.yaml、ledger.sql、reconcile.sql，G02–G09、G13 任务及 [验收矩阵](../tests/acceptance.csv)。复核 [G05](G05.md)、[G06](G06.md)、[G07](G07.md) 开发报告及 [G05 修复](G05-fix.md)、[G06 修复](G06-fix.md)、[G07 修复](G07-fix.md)。开发报告中的 READY_FOR_REVIEW 和修复报告中的 READY_FOR_REGRESSION 都只代表送审。
- 仓库没有 `reviews/`。从同项目交付物读取 [G05 专项原文](/Users/Admin/.codex/visualizations/2026/12/18/01a288ff-6119-7d91-b776-4e3a06bb0a94/G05-independent-review.md) 第 5–6 节及 [联合原文](/Users/Admin/.codex/visualizations/2026/12/19/01a28c53-b4da-7e80-a6ca-ed69497d9e3d/G05-G07-joint-review.md) 第 5、8 节等。附件、可见项目会话和本地交付物未找到 G06、G07 专项全文。两项的原编号和分级据修复矩阵转录，技术判断独立完成。
- 验证使用隔离副本、私有 PG 实例和合成回环服务。正式仓库本次仅新增本报告。未改业务、迁移、契约、原测试、progress，未执行 accept、合并、推送、生产连接或付费调用，未实现 G08。

## 第二章　原始 Review 问题追踪矩阵

路径相对仓库。表内 `store`、`openai`、`sseparse`、`stream` 分别指 `internal/store`、`internal/provider/openai`、`internal/provider/sseparse`、`internal/stream`。测试列省略通常的 Test 前缀。RG 开头的是本轮隔离探针，第九章区分正式与临时测试。最后一列指技术问题本身，缺少原文的整体验收限制另列。

### 2.1 G05 专项原文

|原 ID / 等级|原触发与影响|开发结论及实际变化|独立测试和证据|结论|阻塞|
|---|---|---|---|---|---|
|G05-P0-001 · P0|先存 1900/200，较小已定价快照覆盖，少扣 800,000|报 FIXED。`store/send.go:57–61` 从有无快照改为锁内读取明细，`finish.go:38–57` 逐维比较和复价|UsageHistory、CumulativeEvidence、ProcessRace。1900/100 和 2000/100 带价均拒绝，保留总量 2100，最终 5,400,000，三层 9 分录|VERIFIED_FIXED|否|
|G05-P0-002 · P0|无行号版本的账单可初结、重复使用和被旧版覆盖|报 FIXED。`finish.go:28–33,239–281` 禁两种 Finish 的 VerifiedBill，ApplyBill 才接收带行和修订的账单。002:20–28 隔离旧账|BillEntrance、UpgradePopulatedLedger、SubsequentAttempt。两尝试同一行仅一胜，4→3 保留 4，版本 0 确证零可结清|VERIFIED_FIXED|否|
|G05-P0-003 · P0|运行角色把 SENDING 改回 RESERVED，旧租约再获许可|报 FIXED。`migrations/002_ledger_guards.sql:6–49` 在行组合检查之外增加状态边和标识守卫|StatusGuard、ProcessRace、CommitUnknown。回退获 23514，第二次 BeginSend 拒绝，双进程等待链可见。必须装 002|VERIFIED_FIXED|否|
|G05-P1-001 · P1|已结清后提交、取消、交付失败位或供应商 ID 丢失|报 FIXED。`store/receipt.go:25–56,84–116` 单向合并交付及缺失 ID，`finish.go:191–196` 同态补记|Delivery、DeliveryOnly、RGWire 两种末次 Flush 失败。已提交和投递失败均落库，实扣仍 26,000，两层 4 分录。账单并发不覆盖交付|VERIFIED_FIXED|否|
|G05-P1-002 · P1|NotExecuted 与账单拆开提交可双成功|报 FIXED。`finish.go:64–71,253–259` 结合历史执行事实检查两入口冲突|ExecutionConflict 正序、反序和并发。未执行先赢保留 H，账单先赢保留 9,000,000，另一份冲突证据被拒|VERIFIED_FIXED|否|
|G05-P1-003 · P1|前次释放、下次超预算或取消后请求不能关闭|报 FIXED。`receipt.go:59–86` 锁内检查无后继，`reserve.go:128–160` 同一请求锁仲裁|FallbackClose 的 budget/cancel/race/successor。关闭先赢并发归零且后续拒绝，后继先赢保留 1 步 2 尝试 1 在途。崩溃扫描见 JR-07|VERIFIED_FIXED|否|

### 2.2 G06、G07 专项转录

|原 ID / 等级|原触发与影响|开发结论及实际变化|独立测试和证据|结论|阻塞|
|---|---|---|---|---|---|
|G06-P1-001 · P1|已解码整包或同帧多个事件，在交付前取消会清掉用量|报 FIXED。`openai/receipt.go:33–91` 从按消费进度改为按完整帧记录，Close 后仍可读|CancellationKeepsDecodedEvidence、ReceiptAtCancellationBoundary、RGLink/after-open。JSON 交付前取消仍 SUCCEEDED/SETTLED，无成功终点交付|VERIFIED_FIXED|否|
|G06-P1-002 · P1|累计量下降、输入改变、重复终值的来源不清|报 FIXED。`openai/decode.go:108–119` 保留同值输入，`receipt.go:63–84` 比较后标终值再去重|ContradictoryUsage、UsageFinality、RGWire。总量 4 无尾确认冻结，有同值尾确认只结算 26,000，4→3 中断且保留 4|VERIFIED_FIXED|否|
|G06-P1-003 · P1|UTF-8 BOM 使首个 data 或错误被忽略|报 FIXED。`sseparse/reader.go:50–73` 首帧组装后仅在绝对起点剥一次|BOMFirstDelta、BOMBoundaries、UsageFinality/bom-error。单字节切分可还原，内嵌字符保留，错误首帧被识别|VERIFIED_FIXED|否|
|G06-P2-001 · P2|扩容事件、未消费 JSON 在仍占用时就退槽|报 FIXED。`reader.go:33–43,76–125` 共享一次性 Release，`openai/stream.go:37–62` 以关闭或取消为界|ExpansionLifetime、BufferedJSONSlots。仅余一槽时第二大帧拒绝，32 个未消费响应后再调未产生第 33 次接收，关闭可再借|VERIFIED_FIXED|否|
|G06-P2-002 · P2|响应头已到，残缺 JSON 继续持槽|报 FIXED。`openai/adapter.go:39–48,171–184` 追加正文交换期限|JSONFirstEventTimeout 的 250 ms 配置和 RGDefault 默认 25 秒。父 32 秒仍有效，上游只接收一次并退出|VERIFIED_FIXED|否|
|G07-P1-001 · P1|H2 整连接停读使流级重置也无法发送|报 FIXED。`internal/access/tcp/server.go:40–47` 加整连接无写进展保护，`stream/http.go` 仍用逐帧期限|V21HTTP2ConnectionStall 三轮均虚拟 5 秒写超时、10 秒 Handler 排空，唯一连接槽可再借。FlowControl、HTTP2CancelOneStream 保留兄弟流|VERIFIED_FIXED|否|
|G07-P1-002 · P1|首帧退款后另一流耗光额度，已提交流发不出终止帧|报 FIXED。`stream/buffer.go:44–88`、`wire.go:108–180` 在换帧期间保留 169 B|V20TerminalUnderPressure。4 KiB 全占下故障、成功、额外正文被拒分别产生唯一允许的终点，最后两计数归零|VERIFIED_FIXED|否|
|G07-P1-003 · P1|Next 返回与取消同到，类型化失败或完成事实被遮蔽|报 G02+G06 路径 FIXED。`internal/ports/resume.go:47–60` 保留或 Join 失败，完成另读 Receipt|ReadDeadlinePreservesFailure、JR02EvidenceAtCancellation。failure、joined、end 每种各一 POST、一次读取器关闭、取消后零下游 End|VERIFIED_FIXED|否|
|G07-P2-001 · P2|每帧回调逃逸、重复扫描普通文本|报 FIXED。`stream/wire.go:14–82,154–180` 直接计数和写入，普通文本复制，缓存创建时间|BenchmarkSSE 五输入均 1 alloc/op，转义边界测试通过。修前 3 次仅据原记录，未独立复原旧源码|VERIFIED_FIXED|否|

### 2.3 联合评审原文

|原 ID / 等级|原触发与影响|开发结论及实际变化|独立测试和证据|结论|阻塞|
|---|---|---|---|---|---|
|JR-01 · P1|早期量与同值尾量的事件序列相同|G06 报本包已修，公共表达待定。`openai/receipt.go:33–91` 的 UsageFinal 另存来源|RGWire/early、confirmed、down。前两者执行均成功但账务分别待核与结清。仅限持有原流的当前适配器|VERIFIED_FIXED|否|
|JR-02 · P1|JSON Open 已完成或 SSE End 刚读到就取消|G06 曾报 G02 阻塞，G07 后续改 `ports/resume.go:47–60`，搭配 Receipt。未让取消后的消费者继续拉流|RGLink/after-open、RGWire 两个真实断流、ReceiptAtCancellationBoundary、JR02EvidenceAtCancellation。完成先到保留费用，取消先到不合成终点|VERIFIED_FIXED|否|
|JR-03 · P1|先持久化再交付时最后写错无法补记|G05 报已修。`store/receipt.go:43–56,107–116` 隔离交付和记账列|RGWire/flush-json、flush-sse 及 Delivery。两种末次 Flush 失败均能在初结后补记，未二次计费|VERIFIED_FIXED|否|
|JR-04 · P1|旧 RESERVED 判断与新发送许可交错|G05 报已修。`store/finish.go:158–174` 拦截过期观察者和普通 CANCELLED 免费释放，遗漏 FAILED|ReservedRace、ExpiredReservation 通过。RGStale/failed 三次错误释放，真实完成回执与账单均被拒。见 RG-01|PARTIALLY_FIXED|**是**|
|JR-05 · P1|直接账单可重用，明确未执行仍可补账|G05 报已修。`finish.go:31,239–281` 和 `002:20–28` 封闭无版本入口并校验历史|BillEntrance、ExecutionConflict、V14Revisions、CommitUnknown。版本与唯一键去重，冲突不改账|VERIFIED_FIXED|否|
|JR-06 · P2|已有待核快照后新量被静默忽略|G05 报已修。`finish.go:38–48`、`receipt.go:90–102` 拒绝无可信依据的增长，保留较大可信快照|UsageHistory 正反序、并发和同值重放，GET 2100，旧无价重放 xmin 不变|VERIFIED_FIXED|否|
|JR-07 · P2|前次已释放，无活跃尝试却仍 RUNNING|G05 报关闭操作已修，扫描延后。`receipt.go:61–82` 锁内关闭|FallbackClose 验证主动关闭。前次提交后进程消失仍需 G09 扫描，不能只扫 HELD/PENDING|PARTIALLY_FIXED|否，M1 禁用后备|
|JR-08 · P2|终结前已知供应商号仅在内存|G05 报存储已修，接线延后。`store/send.go:109–132` 增补可重复检查点|ProviderCheckpoint、RGWire/dbfail。末次事务回滚，仍可查 STREAMING、供应商号和原冻结。获取 ID 前崩溃需人工核查|VERIFIED_FIXED|否|
|JR-09 · P2|路由或价目失效时拿不到重复请求指针|G05 报存储已修。`store/reserve.go:22–81` 增同域只读查询，无需构造候选|LookupRequest、RGLink/same100。异主体、异体不返回原 ID，100 次中 99 个同一指针。入口限流先行仍可能 429|VERIFIED_FIXED|否|
|JR-10 · P3|只保存 ports.Sink 会遗失 Close|G07 报生命周期已修，工厂延后。`stream/sink.go:90–147` 补取消回收和等待，`ports/ports.go` 仍无 Close|AbandonBufferedOutput、CancelIdleAndDrain 和 RGLink 均回零。只持接口且上下文未撤销时仍须保留具体清理句柄|PARTIALLY_FIXED|否，G08 工厂负责|

### 2.4 防止假修复的复核

跟踪差异中，`edges_test.go` 把无版本零账单改成先拒绝、再待核、最后按版本 0 确认零，原两次尝试及确证零检查保留。`reconcile_test.go` 从只看某一组非空收紧为四元组全等。没有发现为过关删掉既有资金断言。G06 的修前文件可比，G07 未跟踪旧测试无法逐字审计。G07 报告记载整连接用例曾要求总计 8 秒内退出，现分别限制首次网络超时和 TLS 排空。实测合计 10 秒，**没有**通过 8 秒整体上限的证据。V21 仍检查阻塞解除、额度、连接槽及兄弟流。

没有发现新增自动生成重试、额外缓存队列、全局写锁、忽略 Flush 错误或后台写者。仅连接失败后重读数据库胜者与证据幂等重放可见。单线程测试之外已做双池和父子进程竞争。报告中声称已修而异常分支仍在的明确实例是 JR-04。新影响见 RG-02。未认定原问题为误报。原 G06 报告对 G02 的阻塞观察属于当时的并行状态，已按本轮实际版本更新。

## 第三章　G05 回归验证

### 3.1 账务和事务

[Reserve](../internal/store/reserve.go) 在认证域内检查键、正文、任务与步骤。先锁可选任务、请求、已有尝试，再由 [001](../migrations/001_ledger.sql) 触发器按租户、项目、任务顺序锁账户。插入竞争由唯一约束仲裁，失败事务回滚后另开短事务查胜者。`lockLease` 先不加锁定位不可变关联，再按序复核身份、租约、截止、号次、金额和价目。READ COMMITTED，调用上限 5 秒，回滚另限 1 秒，模型 I/O 在事务外。测试在末层阻塞时验证先前的父层锁，取消后无残留。

一次成功确认的 BeginSend 仅给原执行者一次发送资格。`MarkStreaming` 不增加许可。首次 Finish 变更请求和尝试，归还一次并发，写 outbox 与各层分录。PENDING 继续冻结，已结清仅由可信账单追加差额。交付补记不再触发财务列。`GetRequest` 单语句按租户、项目、主体过滤，仅 SETTLED 返回可见实扣，包括 0。错项目查询返回 NotFound。运行角色不能直接修改余额、流水与 outbox，不能回退授权状态。数据库守卫不验证外部执行事实的真实性。

[pricing](../internal/pricing/pricing.go) 固定每百万输入、输出单价，用高精度 decimal 按项向上取整至 USD 小数第九位，加固定费，取最低费，再检查 int64。UpperBound 检查有效期与上下文，BeginSend 再查价格有效性，已完成按锁定的价目复算。单测覆盖大乘积、极端价格、负数、舍入及最终溢出。存储只复核最低可行 H，不能从 Reservation 反推完整聊天模板与输出硬上限，真实上界仍由受信编排计算。

### 3.2 V12–V15 和故障证据

各场景运行 `make test-ledger` 一轮以及带标签 race 三轮。单位为单个账户层的 USD nanos，层间不得相加。

|用例|环境与实测|判断|
|---|---|---|
|V12|单进程 100 个同步起跑，同键同体，首轮 16 条池连接。1 请求、1 尝试、99 个同一 ID 冲突。100 次 BeginSend 恰 1 次许可。1 事件、2 分录，每层冻结 8,000,000|PASS|
|V13|任务限额 12,000,000，并发各预占 8,000,000。仅 1 成功，另 1 超预算。三层冻结一致，1 事件、3 分录，步骤/尝试/并发 1/1/1|PASS|
|V14|3 个并发回执只初结一次，5,400,000。账单修订 1、4、4、3、2，重放原回执，同版异额遭拒。最终版本 4、实扣 4,000,000，冻结 0，4 事件、12 分录|PASS|
|V15|末层差 1 时请求、尝试、流水、计数均 0。已写分录后触发 LG099 时原冻结 8,000,000 保持、实扣 0。撤故障后同笔结清 5,400,000|PASS|

- **内存、单连接、多连接、跨进程分开计。** 纯定价与分类无 PG。CommitUnknown 的故障池只有一槽，丢弃真实 COMMIT 确认，重借槽后占用 0。Reserve 未交付租约，BeginSend 不再授权，Finish、账单与更正重放只记一次。最终 2 请求、2 尝试、5 事件、15 分录，单层冻结 8,000,000、实扣 3,000,000。V12–V15 使用实际 PG，多连接同步争用以 V12、V13、V14 为主。
- **双池实例模拟。** RGInstances 两个独立 pgxpool、两个 Ledger，同一进程各处理 50 次。三轮各 1 个 ID、1 许可、供应商接收 1、1 次结算、2 事件和 4 分录。**独立进程** ProcessRace 通过 `pg_locks` 和 `pg_blocking_pids` 观察两个后端排队，分别验证同租约授权和用量冲突。没有把两池等同于两台主机。
- **进程退出。** RGCrash 在子进程已提交 Reserve 或 BeginSend 后立即退出 17。父进程通过另一连接读到 RUNNING 和原阶段 HELD，三层各冻结 8,000,000，重复准入指向同一个 ID，SENDING 无法再次授权。子进程没有发模型请求。到期抢占另由 ExpiredReservation 验证，未运行 G09 worker。
- **证据限制。** 新 [002](../migrations/002_ledger_guards.sql) 已在隔离新装与带数据升级中实测，旧无版本结清不能直接套新修订。未核查生产安装。JR-04 表明状态边、唯一键与流水内部一致仍不足以证明解冻正确。

### 3.3 四组对账的实际结果

直接读取 [reconcile.sql](../contracts/reconcile.sql) 的 BEGIN、四个 SELECT 与 COMMIT。健康对照含 HELD、PENDING、SETTLED，共 3 请求、3 尝试、5 事件、13 分录。每次损坏前都先断言健康。首轮 43 次取数，39 次全零，4 次为以下预定错账。三轮 race 共取数 129 次。

|样本|余额/流水/尝试|账户层数|任务计数|事件归属|
|---|---:|---:|---:|---:|
|健康样本|0|0|0|0|
|余额差 1|1|0|0|0|
|项目层错误|1|3|0|5|
|任务并发归零|0|0|1|0|
|事件归属错配|0|0|0|3|
|RG-01 错误解除冻结后|0|0|0|0|

最后一行是独立负例。请求、尝试、分录和余额都承认了一次错误的免费结论，内部重算无法发现外部已执行。验收必须同时保留供应商端接收数、完成凭据和账本结果。

## 第四章　G06 回归验证

[HTTP Client](../internal/provider/httpclient/client.go) 每部署持有一个可复用 Transport，直用一次 RoundTrip。固定配置地址，每次重建仅含供应商授权、内容类型和 Accept 的请求，关闭环境代理和压缩。正长度、无 GetBody、无幂等头。收到 307/308 直接关闭响应，错误只保留安全关联号、分类、状态及可解析的退避秒数。未取得连接的本地失败可给 NotExecuted/NoCharge，GotConn 后出错默认 PossiblySent/CostUnknown。拒绝把 429 或 5xx 当免费证明。仅出站 H1.1，支持 H2 的受信 TLS 对端仍见 HTTP/1.1、实收 1。未测试出站 H2 GOAWAY、REFUSED_STREAM 或代理重放，当前开关也不暴露这条路径。

[Adapter](../internal/provider/openai/adapter.go) 使用父请求、Lease、总上限三者最早期限。拨号及 TLS 各 3 秒，响应头 25 秒，普通 JSON 还单独覆盖正文，SSE 首进展 25 秒、后续 20 秒。心跳和空事件不延长进展。RGDefault 实测仅返回部分 JSON 时 Open 用时 25.003 秒，父期限尚未到，上游取消退出。Open 失败自己关闭。成功后 JSON 正文已关、槽留至消费完或取消，SSE 单读者配合 Once 关闭，ReadStream 持有关闭责任。主动取消和无 EOF 的 Body 均有专项测试。

|场景|实测判断|结论|
|---|---|---|
|V16|SnapshotsWaitForDone 和 BlockedReader 在 Finish、空 choices、重复 usage、延迟 DONE 下保留累计快照。RGWire 同值尾确认两次仅收一次费用。下降或迟到 error 不成功|PASS|
|V17|Redirect 中 307、308 各接收 1，目标服务器 0。ReusedConnectionLost 的预热和故障请求共 2 次物理接收、2 次取连接、1 次复用，无第 3 次。RGLink/307 独立计数 1|PASS|
|V18|实际 G03 发完正文后断开，1 次接收，未知执行终态和 PENDING，冻结 8,000,000，实扣字段缺失，已提交流只见一次 error。另测可信终点缺 usage 得 SUCCEEDED/PENDING|PASS|

SSE 只在合法空行后派发，支持 LF、CRLF、分段 UTF-8、注释、多行、粘包和起点 BOM。未闭合的 DONE 不会被 EOF 提升为成功。checkWire 校验 UTF-8、转义、重复键和深度，DTO 拒绝未知语义。`Sequence` 控制事件顺序，`ReceiptStream` 独立保留执行、关联号、快照、完成和失败。Final 只是最终来源标志，G06 不生成金额。当前仅适用于输入固定、输出累计的两维文本模型。估算、多维计价和缺失费用不能伪装为已知零。

## 第五章　G07 回归验证

[Sink](../internal/stream/sink.go) 只有一个同步 Emit 写者，以每流 TryLock 拒绝并发写入。下游请求控制取消，Config.Cancel 只撤销本尝试。取消回调调早局部写期限，不写正文或 Flush，释放 ioMu 后再等流锁。drained 仅关闭，Close 解锁后等待，重复 Close 安全。ReadStream 和 OpenAI 内部各有幂等关闭保护。没有逐事件生产协程或阻塞发送队列。成功终点需外部明确交付，Close、取消、EOF 均不制造 DONE。

|场景|独立证据|结论|
|---|---|---|
|V19|V19RoleThenFault 零写、零头、零 Flush。真实回环 role 后错误经 Adapter 和 Sink 未提交成功头，探针可映射 502|PASS|
|V20|V20OneErrorNoDone、ReadStreamEOF、TerminalUnderPressure 和 RGWire/dbfail。已提交且可写时一个错误、零 DONE。下游写已失败时停止，禁止再补发|PASS|
|V21|原文和转义后帧上限 256 KiB。实 TCP/TLS H2 单流窗口 16 KiB、写 128 KiB、逐帧 250 ms，兄弟流同连接继续。整连接阻塞用真实 TLS/H2 加 net.Pipe，虚拟 5 秒写超时、10 秒退出。额度和连接槽均回收|PASS|

[写控制](../internal/stream/http.go) 先检查 Flush 和局部期限能力，WriteHeader 前置 committed，短写、写错、Flush 错不复位。每帧取请求和配置较早期限，成功的非末帧清除期限。末次 Flush 报错时字节可能已经送出。RGWire 的 SSE 末帧测试令 FlushError 返回错误，客户端仍读到一次 DONE，数据库已正确记录交付失败，不能再发第二终点，也不能从报错推出客户端必定没收到。

[输出额度](../internal/stream/buffer.go) 用实例共享原子额度，扩容时旧新数组同时计，帧间仅留 169 B 终止信用。JSON 默认总上限 1 MiB，Finish 及后续 usage 预检尾部。CancelBlockedIO 解除 Write 和 Flush 阻塞，CancelIdleAndDrain 的 64 SSE 加 64 JSON 共取消 128 次，重复关闭后 Used/Charged 都为 0。CancellationAndEnd 每轮 32 次交错，至多一个 DONE。未观察到永久阻塞、双终结或确定泄漏。额度不含 TLS、内核、G06 解码对象和 GC，未证明常驻内存硬上界。零星连接写进展可能延后整连接保护。仅实现 Flusher 的包装器不能返回底层 Flush 错，G13 仍须以真实 LQUIC 复验局部期限、流取消及同连接隔离。

## 第六章　跨模块接口兼容性分析

### 6.1 类型、状态和所有权

以 [G02 端口](../internal/ports/ports.go)、[领域对象](../internal/domain/types.go)、[状态](../internal/domain/state.go)、[证据](../internal/domain/decision.go)、[事件](../internal/domain/event.go) 及其当前实现为准。下表省略部分返回 error。COMPATIBLE 表示直接消费，PARTIAL 表示需要保留特定能力或受约束输入，INCOMPATIBLE 表示现有路径无法安全兑现相应保证。

|接口或交界|判定|当前真实能力与缺口|
|---|---|---|
|HTTP → common.NewHandler → common.Chat(ctx)|COMPATIBLE|鉴权、解析、摘要、身份、服务器截止与响应包装已可用。G08 仍要填 ConfigVersion 并在发送前复查 Authorized|
|已授权 Request → 幂等查询|PARTIAL|`(*store.Ledger).LookupRequest(ctx, q)` 按键查原 ID，非 ports.Ledger 方法。`common.LookupRequest(ctx, ledger)` 是 GET 按 ID 读取，两者不可混用|
|Candidate、PriceBook → Reservation|PARTIAL|`pricing.UpperBound(c,inputMax,cap,now)` 可算 H，输入模板上界、输出硬限制与可信部署需 G08 固定|
|Ledger.Reserve(ctx, Reservation) → Lease|COMPATIBLE|原子预占，Conflict 带胜者 ID。Lease 包含认证主体、请求、尝试、序号、冻结、价目版本与期限|
|BeginSend(ctx, Lease) → Attempt|COMPATIBLE|确认成功的调用者才能构造 `Attempt{Lease,Candidate}` 并 Open 一次。Lease 可复制，不能把持有值等同于许可|
|Adapter.Validate(Intent,Candidate)、Open(ctx,Attempt,Intent)|COMPATIBLE|本地预检后才预占，发送前重验，失败由 Open 清理，不自动重试|
|ports.Stream.Next(ctx) → Event|COMPATIBLE|实际名为 Stream。ReadStream 接受同步回调和可空 ResumeFunc，M1 为 nil。Finish 表示模型原因，End 才是协议完成|
|Usage、Complete、Failure → Outcome|PARTIAL|`openai.ReceiptStream.Receipt()` 才有 UsageFinal 和 Complete，普通 Event/Stream 无此保证。保留原流和类型化错误，不能由最后一个事件猜费用|
|MarkStreaming、关联号检查点|PARTIAL|MarkStreaming 只收 Lease。具体 Ledger.BindProviderRequest 可先写稳定 ID，空值跳过、冲突需核验。检查点前崩溃仍有窗口|
|Sink.Emit(Event)、Committed()|COMPATIBLE|SSE 首个可提交事件前推进流状态，JSON 暂存。G06 校验协议、ReadStream 校验序列、G07 校验交付顺序，没有重复实际发送或计费|
|Sink.Close、Budget、Context|PARTIAL|只保留 ports.Sink 会丢 Close。工厂持有具体 *stream.Sink 并 defer Close。请求、尝试、独立清理的 Context 生命周期不同|
|Finish(ctx,Outcome) 的结清、待核、版本账单|COMPATIBLE|仅最终可信用量配固定价目才提交 VerifiedUsage+Amount，冲正只走具体 ApplyBill。领域可表达 VerifiedBill，普通 Finish 更严格|
|旧观察者与发送者的免费终结|INCOMPATIBLE|普通 Finish 未区分 RESERVED 失败与 SENDING 后持证失败，见 RG-01。不能以“仅调用一次”代替存储前置条件|
|CANCELLED/PENDING 后的独立补证|PARTIAL|普通 Finish 拒绝，FinishAfterSend 的文档限定原授权者。恢复进程不应冒充发送者，见 RG-02|
|终结后交付补记|PARTIAL|具体 `RecordDelivery(ctx,Lease,store.Delivery)` 可补记且不重复记账，同态重放亦可。基础 Ledger 没有独立交付方法，原 outbox 载荷不会追改|
|GET 与跨域访问|COMPATIBLE|GetRequest(ctx,Principal,RequestID) 可按域读取。G08 需映射 404 和缺失金额，不能序列化内部原始凭证|
|恢复扫描、可靠投递、H3|NEED_EVIDENCE|G09、G13 后续能力。现有持久事实和 H2 受控测试无法代替恢复 worker、外部账单来源及 UDP 实测|

[ReadStream](../internal/ports/resume.go) 负责关闭输入并等待幂等关闭完成，遇取消不再交付。遇到同次返回的 Failure 通过 errors.As 和 errors.Join 保留两类原因。普通失败路径可能仅返回中断原因，Open 返回的 StatusError 也可能附退避提示。应同时读取源 Receipt、调用错误、上下文和交付状态。ReadStream 默认清理路径不向外转交 Close 错误，当前 OpenAI Close 始终返回 nil。其他实现若需要审计关闭错误，应另约定报告方式。失败原因只存白名单。上游停止执行、客户端投递失败与账单可信度是三个独立判断。

**装配结论。** 测试只调用既有类型和方法，没有向端口补造方法。受控适配器保留原流、具体 Ledger 和 Sink 即可完成主路径，不需要破坏 OpenAPI、账本 DDL 或更改现有端口签名。纯 ports.Ledger/Stream/Sink 组合会擦去上述扩展能力。G08 前必须把普通免费失败的预期阶段与发送者证明约定清楚，优先利用已有具体方法并统一状态检查。若决定调整共享 Go 端口，先由 G02 独立提供兼容扩展和契约测试，不能令 ports 反向依赖 store/openai。G08 不能暗中补写账本或绕过已确认的状态边。

### 6.2 依赖图和时序

实线模块依赖对应当前源码，虚线表示隔离测试装配或未来工作。以下四张时序和生命周期图表达预期编排，实测覆盖见第七、九章。正式程序仍只有健康检查。

```mermaid
flowchart LR
  T["G04 TCP / TLS"] --> H["共享 Handler"]
  H --> A["auth 与身份摘要"]
  H -.-> E["隔离契约测试 / 未来 G08"]
  E -.-> L["G05 store"]
  E -.-> O["G06 openai"]
  E -.-> S["G07 stream"]
  E -.-> P["G02 ports / ReadStream"]
  P --> D["domain"]
  S --> P
  L --> P
  O --> P
  O --> C["httpclient H1"]
  O --> F["sseparse"]
  C --> U["G03 回环供应商"]
  L --> B["pricing"]
  L --> Q["PG16 / 001 + 002 / 流水"]
  W["未来 G09"] -.-> Q
  X["未来 G13"] -.-> H
```

**正常请求。** RGLink 覆盖 JSON、SSE、同键重复、拆包与粘包。图中终点暂存只需一个 Event。

```mermaid
sequenceDiagram
  participant C as 客户端
  participant H as G04
  participant E as 唯一执行循环
  participant L as G05
  participant U as G06 与模拟上游
  participant S as G07
  C->>H: TLS H2 POST
  H->>E: 已鉴权 Intent 与期限
  E->>L: LookupRequest
  alt 重复或竞争失败
    L-->>E: 原请求 ID
    E-->>C: 409 和原指针
  else 新请求
    E->>U: Validate 本地预检
    E->>L: Reserve 固定配置和 H
    L-->>E: 确认 Lease
    E->>L: 授权复查后 BeginSend
    L-->>E: 事务确认
    E->>U: Open 一次
    E->>L: 有稳定 ID 时 BindProviderRequest
    loop 单读者同步消费
      E->>U: Next
      U-->>E: 规范事件
      opt SSE 首次可提交
        E->>L: MarkStreaming
      end
      E->>S: Emit 非 End 事件
    end
    E->>U: 读取 Receipt 并关闭
    E->>L: Finish 已确认的执行和费用
    L-->>E: 持久化确认
    E->>S: Emit End
    S-->>C: JSON 或唯一 DONE
    E->>L: 补记交付结果
  end
```

**客户端取消。** RGWire 覆盖真实 H2 取消，RGLink 与 JR02EvidenceAtCancellation 覆盖完成先到。回调不发起第二个终结事务。

```mermaid
sequenceDiagram
  participant C as 客户端
  participant E as 执行循环
  participant S as Sink
  participant U as 上游流
  participant L as Ledger
  C--xE: 请求取消
  par 下游
    E-->>S: 请求 Context 取消
    S->>S: 调早写期限并释放额度
  and 上游
    E-->>U: 取消尝试并 Close
    U-->>E: Next 返回或已完成
  end
  E->>U: 读取原流 Receipt
  alt 可信完成先到
    E->>L: SUCCEEDED 加已知费用或 PENDING
    E->>L: 记录取消及投递失败
  else 已发送但完成未确认
    E->>L: CANCELLED 和 PENDING
  else 仍在 RESERVED
    E->>L: 仅锁内阶段匹配时释放
  end
  E->>S: Close 等待回调结束
```

**费用未知。** 内容完成和实际金额可以分别确定。图中 worker 与人工队列尚未实现。

```mermaid
sequenceDiagram
  participant U as G06
  participant E as 执行循环
  participant L as G05
  participant C as 客户端
  participant W as 未来 G09
  U-->>E: 无终值或中途断开
  E->>L: 独立限时 Finish 保留 H
  L-->>E: PENDING 已确认
  alt 完整 End
    E-->>C: 成功终点
  else 已提交且可写
    E-->>C: 一次 error 后关闭
  else 尚未提交
    E-->>C: 安全错误或停止交付
  end
  W->>L: 读未决和关联号
  alt 可信账单行和版本
    W->>L: ApplyBill 初结或仅补差
  else 无法核验
    W->>W: 保持冻结并人工核查
  end
```

**资源生命周期。** 事务借出的连接只在一次短调用内持有。尝试取消不关闭共享下游连接。

```mermaid
flowchart TD
  A["请求 Context / G04 准入槽"] --> B["读完有界请求体并检查权限"]
  B --> C["Reserve 短事务"]
  C --> D{"BeginSend 提交确认"}
  D -->|否| N["禁止发送 / 查主库或待恢复"]
  D -->|是| E["派生尝试 Context 与 Sink"]
  E --> F{"Open"}
  F -->|失败| G["关闭 Body 并归还未移交的槽"]
  F -->|成功| H["单读者 / JSON 槽或 SSE 帧租约"]
  H --> I["解码归还扩容槽 / Emit 同步写或暂存"]
  I -->|下一事件| H
  I -->|终点或异常| J["关闭上游 / 读取只读证据"]
  H -->|取消或读错| J
  G --> K["独立限时清理 Context"]
  J --> K
  K --> L{"Finish 提交确认"}
  L -->|成功且允许交付| M["一次终点 / 补记交付"]
  L -->|未确认或失败| O["禁止成功终点 / 保留恢复线索"]
  O --> P["Close 等回调 / 退还数组和终止额度 / 取消尝试"]
  M --> P
  N --> Q["归还入口槽并结束请求"]
  P --> Q
  Q --> R["服务排空后关闭空闲连接及 PG 池"]
```

## 第七章　24 个联合异常场景验证结果

**读表约定。** R/A/B 分别是 Request、Attempt、Billing。H 为每层预占，C 为确认实扣，示例 H=8,000,000、最终用量 1/3 时 C=26,000。金额“缺”指对外无实扣值。“提交”指模型响应发生首次写，不含另行映射的 HTTP 错误。重试/切换两列合写，均针对自动再次生成。M1 上限一次，数据库回执重放、只读查证和人工修订不计为生成重试。

网络与协程列采用以下退出规则。**入口**为结束或拒绝入站、释放槽，无上游读者。**正常**为单读者关闭 Body、归还槽、关闭 Sink、释放尝试 Context。**中止**为取消尝试、打断上游读及局部写、等待关闭回调、归还额度。**未打开**为 Open 自行清理失败连接和槽，调用者释放 Sink。**进程退出**由系统回收本地连接和协程，数据库状态另行处理。**排空**为先停准入、等 Handler 和 Serve，超时后强停并留待核。表格的“实测”均指隔离验证，不表示 G08 服务已交付。

|号与场景|上游可能执行|提交|重试/切换|R / A / B 预期或实测|冻结与费用|网络与协程|需 G09|验证层级与证据|阻塞 G08|
|---|---|---|---|---|---|---|---|---|---|
|01 正常非流式|已执行|初结后是|否/否|SUCCEEDED / SUCCEEDED / SETTLED|退 H，扣 C|正常|否|已实际验证，RGLink/json，1 POST|否|
|02 正常 SSE|已执行|首个正文或合法 Finish 时是|否/否|SUCCEEDED / SUCCEEDED / SETTLED|退 H，扣 C|正常|否|已实际验证，split、merge 各一 DONE|否|
|03 同键同体|胜者执行，重放无新增|胜者是，其他仅 409|否/否|胜者 SUCCEEDED / SUCCEEDED / SETTLED，重复无新行|仅胜者退 H 扣 C|胜者正常，其余入口|否|已实际验证，100 请求、99 个 409，服务端同指针、1 POST|否|
|04 用户预算不足|未发|否|否/否|无 / 无 / 无|无新增冻结、实扣|入口|否|仅完成模块级验证，V15 末层拒绝|否|
|05 竞争剩余额度|仅胜者可发|预占时否|否/否|胜者 RUNNING / RESERVED / HELD，败者无行|仅一笔 H，费用缺|败者入口，胜者待授权|异常遗留才需|仅完成模块级验证，V13 真实三层账户|否|
|06 Reserve 后崩溃|未发|否|否/否|RUNNING / RESERVED / HELD，期满抢占后 CANCELLED / CANCELLED / RELEASED|先留 H，抢占成功退 H，零成本|进程退出|是|已实际验证，RGCrash 和 ExpiredReservation 分段，自动扫描尚未实现|否|
|07 BeginSend 后崩溃|持久状态无法证明未发|否或未知|否/否|RUNNING / SENDING / HELD，恢复目标 UNKNOWN / UNKNOWN / PENDING|保留 H，费用缺|进程退出|是|已实际验证，RGCrash 未发包即退出，旧许可不可再获，恢复仅静态推演|否，须封闭 RG-01|
|08 建连失败|GotConn 前确未发|否|否/否|FAILED / FAILED / RELEASED，仅限确证未执行免费|退 H，零成本|未打开|提交不明才需|仅完成模块级验证，PolicyAndNoSend 实收 0，RGStale/owner-failed 独立验证释放|路径正常，见 RG-01|
|09 收到后返回前断开|可能执行|否|否/否|UNKNOWN / UNKNOWN / PENDING|留 H，费用缺|未打开|是|已实际验证，disconnect-before 实收 1，探针 502|否|
|10 上游 429|可能执行|否|否/否|UNKNOWN / UNKNOWN / PENDING|留 H，费用缺|未打开|是|已实际验证，RGLink/429 和 StatusIsNotCostProof，1 POST|否|
|11 上游 5xx|可能执行|否|否/否|UNKNOWN / UNKNOWN / PENDING|留 H，费用缺|未打开|是|已实际验证，回环 500 实收 1，另测状态归类|否|
|12 仅 role 后异常|可能执行|否|否/否|UNKNOWN / UNKNOWN / PENDING|留 H，费用缺|中止|是|已实际验证，role-fault 可返回 502，零 DONE|否|
|13 首正文前取消|已开流，可能执行|否|否/否|CANCELLED / CANCELLED / PENDING|留 H，费用缺。仍 RESERVED 才条件释放|中止|是|已实际验证，RGWire/cancel-pre 在 Start 后取消真实 H2，上游 cancelled|否|
|14 首正文后取消|已执行，未确认完成|是|否/否|CANCELLED / CANCELLED / PENDING|留 H，费用缺|中止|是|已实际验证，客户端读一字节后断流，上游 cancelled，无正常终点|否|
|15 客户端停读|可能已执行|通常是|否/否|中止先到可为 CANCELLED / CANCELLED / PENDING，完成先到按 20|未知留 H，确证扣 C|中止，整连接停滞另受写进展保护|未知时是|仅完成模块级验证，V21 H2 流控、整连接阻塞及兄弟流，未联 PG 慢读|否|
|16 超大 SSE|可能已执行|首帧前否，后续是|否/否|首个超大帧实测 UNKNOWN / UNKNOWN / PENDING|留 H，费用缺|中止|是|已实际验证，G03 oversize。下游转义后过大另由 V21 验证|否|
|17 Flush 失败|末次时已完成|是|否/否|末次 SUCCEEDED / SUCCEEDED / SETTLED，标投递失败|退 H 扣 C，不能退款。中段未知留 H|中止，不补写|补记或费用未知才需|已实际验证，RGWire 末次 FlushError 注入，JSON、SSE 各 1 POST|否|
|18 缺最终 usage|已执行并完成|是|否/否|SUCCEEDED / SUCCEEDED / PENDING|留 H，费用缺|正常|是|已实际验证，missing 和 early 均可完成，后者保留非最终快照|否|
|19 重复 usage|已执行并完成|是|否/否|SUCCEEDED / SUCCEEDED / SETTLED|同值终确认只扣一次 C，退 H|正常|否|已实际验证，confirmed 两次尾量、两层 4 分录。下降进入待核|否|
|20 完成与取消同到|按已验证完成排序|是或否|否/否|完成先到 SUCCEEDED / SUCCEEDED / SETTLED 或 PENDING，反序见 13、14|有终值扣 C，否则留 H|停止交付并中止，独立清理|无终值或补记失败时是|已实际验证，after-open、真实断流。SSE End 同读用 JR02 同步屏障|否|
|21 结算事务失败|已执行，内存有终值|SSE 是，JSON 否|否/否|回滚仍 RUNNING / STREAMING 或 SENDING / HELD|保留 H，实际费用待回执确认|中止，可写时一次 error|是|已实际验证，RGWire/dbfail 确认 STREAMING 和已绑定 ID，1 事件 2 分录，无 DONE|否|
|22 结算提交不明|可能或已执行|不变，禁止抢先成功|否/否|确认前可能 RUNNING / 在途 / HELD 或已终结。样例 UNKNOWN / UNKNOWN / PENDING|查主库，原 H 或已扣 C，不重复变动|关闭故障连接，独立重读|未确认时是|仅完成模块级验证，CommitUnknown 真实丢确认、重放与池回收|否|
|23 多实例同请求|仅胜者执行|双池试验无下游|否/否|SUCCEEDED / SUCCEEDED / SETTLED，失败者同指针|仅一笔退 H 扣 C|正常，上游关闭、双池归还|否|已实际验证，RGInstances 两池同进程各 50 请求，另有 ProcessRace 跨进程授权|否，非多机验证|
|24 排空与活跃请求|已开始者可继续|首帧已提交|否/否|完成则 SUCCEEDED / SUCCEEDED / SETTLED 或 PENDING，强停遗留待恢复|按证据扣 C 或留 H|排空|强停时是|仅完成模块级验证，RGDrain 实际 TLS H2 活跃流、TestDrain、SIGTERM。带账务强停仅静态推演|否|

表中无单独阻塞的常规场景不消除第八章的跨场景反例。07 或 08 的旧终结者与 01 的实际完成交错时，原本成立的预期会被打破。以上 24 项不把未实现的 G09 自动恢复、G13 UDP 或生产拓扑算入通过项。

## 第八章　本次修复引入的新问题与未消除的反例

### RG-01 · P1 · JR-04 只挡住旧取消，旧失败仍能解除发送后的冻结

**归属 G05，阻塞。** [finish.go:158–174](../internal/store/finish.go#L158) 针对普通免费终结的阶段限制只匹配 AttemptCancelled。[状态机](../internal/domain/state.go) 允许 RESERVED 和 SENDING 都变为 FAILED。`classify` 会排除已有执行、用量或 STREAMING 等矛盾，却无法辨别未进入 STREAMING 的失败证据来自哪个观察时刻。绑定请求号本身也不证明执行或免费。

1. 两个 Ledger 指向相同测试库。观察者读到 RESERVED/HELD，据此准备 FAILED、Unavailable、NotExecuted、NoCharge。发送者随后确认 BeginSend。
2. 发送者实际 Open 一次，G03 实收 1 次，普通 JSON 经 ReadStream 完成。Receipt 显示 Complete、UsageFinal，输入 1、输出 3。BindProviderRequest 已提交，尚未 Finish。
3. 观察者使用旧结论调用普通 Finish。三轮均返回 nil，R/A/B 变为 FAILED/FAILED/RELEASED，3 层冻结、实扣均为 0，只有 2 事件、6 分录。
4. 发送者按锁定价格提交 26,000，返回 invalid billing evidence。匹配请求号的版本 1 账单再返回 invalid state transition。四个结果集仍然全空。对照组仅改为 CANCELLED，或用 ReleaseExpiredReservation，旧操作均被拒，随后正常入账 26,000。

这是内部第二个终结者依据过时阶段推断免费造成的可复现错误。模拟供应商没有产生真实费用。没有证明外部用户可直接触发、正常单终结者必然出错或存在第二次实际发送。与原 JR-04 同根因，**不计作新引入**。不能一律禁止合法的发送者在拨号前失败时释放，亦不能仅以是否有供应商 ID 判断。

**最小处理方向。** 让来自 RESERVED 的所有免费结束在同一事务中匹配预期阶段，覆盖 FAILED 和 CANCELLED。SENDING 以后由唯一获权者携带独立未执行、无费用证据通过明确入口结束。观察者只用受条件保护的抢占，不根据旧读构造免费证明。验证双方分别先获锁、已绑定和无 ID、JSON 完成未落账、STREAMING、重复回执、真建连失败。要求许可已经确认后旧结束永远无法解冻，真凭证仍能入账或合法释放。

### RG-02 · P2 · REGRESSION · CANCELLED/PENDING 的后到免费证明被普通入口拒绝

**归属 G05 与 G09，G02 明确合同。** 同一份 RGRecover 在 HEAD 和当前副本各跑三轮。先以 PossiblySent、未知费用写 CANCELLED/PENDING，保留 8,000,000。之后独立给出 NotExecuted 和 NoCharge，无用量、无 Streaming、无冲突执行事实。HEAD 普通 Finish 三次均 RELEASED，新版三次均返回 invalid state transition，继续 PENDING。同样操作用于 UNKNOWN 和 FAILED 前后均成功。

`finish.go:171–174` 同时挡住了非首次的已终结待核补证。新增 `FinishAfterSend` 在原发送者仍在时可用，独立对照中只释放一次。该方法注释限定唯一发送者。进程退出后恢复者没有对应的已证实免费补证入口。ApplyBill 的零额账单表示已结清零，与未执行的 RELEASED 语义有别。此处是保守冻结和兼容性回归，未出现错误扣款。HEAD 只作提交级对照，准确引入时点受修前脏树限制。

建议为终态 PENDING 的独立免费证据明确权限及一致性检查，既不能让旧观察跨过 SENDING，也不能把所有迟到证明永久拒绝。G08 前约定原执行者路径，G09 上线前补无原执行者、重复证明、与账单并发、拒绝冲突的实库回归。未核清前维持冻结，禁止 TTL 清零。

### 最小复现

下段是本轮实际执行的精简探针。只在**包含未跟踪文件的隔离副本**的 `test/integration/ledger/min2_test.go` 使用。首例隔离账本阶段问题，完整物理接收证据见 RGStale。次例刻意测试普通入口的兼容性。使用本报告第九章的隔离库条件运行 `go test -race -tags=ledger_integration -run '^TestRGMinimum$' -count=1 -timeout=90s -v ./test/integration/ledger`。本次两个子例都失败，退出 1。

```go
//go:build ledger_integration

package ledger_test

import (
    "testing"
    "github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestRGMinimum(t *testing.T) {
    t.Run("old-failure", func(t *testing.T) {
        db, l, r := fixture(t, 12_000_000)
        k, err := l.Reserve(db.ctx, r)
        check(t, err)
        old := domain.Outcome{Lease: k, Status: domain.AttemptFailed,
            RequestStatus: domain.RequestFailed, Reason: domain.Unavailable,
            Evidence: domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}}
        check(t, l.BeginSend(db.ctx, k))
        check(t, l.BindProviderRequest(db.ctx, k, "fixture-1"))
        if l.Finish(db.ctx, old) == nil {
            t.Error("stale pre-send failure released SENDING")
        }
        db.balances(t, 3, 8_000_000, 0)
    })
    t.Run("late-proof", func(t *testing.T) {
        db, l, r := fixture(t, 12_000_000)
        o := sent(t, db, l, r)
        o.ProviderRequestID = ""
        o.Status, o.RequestStatus = domain.AttemptCancelled, domain.RequestCancelled
        o.CancelRequested = true
        o.Evidence = domain.Evidence{Execution: domain.PossiblySent}
        check(t, l.Finish(db.ctx, o))
        db.balances(t, 3, 8_000_000, 0)
        o.Evidence = domain.Evidence{Execution: domain.NotExecuted, Cost: domain.NoCharge}
        check(t, l.Finish(db.ctx, o))
        db.balances(t, 3, 0, 0)
    })
}
```

## 第九章　真实测试命令及执行结果

### 9.1 验证环境与基线命令

A 为本机 Apple M2、darwin/arm64、Go 1.27.3、CGO_ENABLED=1、模块 Go 1.26.0，pgx/v5 5.12.0、decimal 1.4.0。本轮 Go 测试使用 `GOPROXY=off GOFLAGS=-mod=readonly` 和本地依赖。B 为 A 加私有 PostgreSQL 16.16，数据库名 `gateway_ledger_test`，禁 TCP，仅本轮独占的 Unix socket。随机 schema、非所有者运行角色，statement_timeout 和 idle_in_transaction_session_timeout 各 15 秒。C 为隔离副本加 B，所有 HTTP 对端只用回环或 net.Pipe。未用用户已有数据库。表中“无”指执行输出无跳过，非测试命令记“—”。普通非 verbose 命令另用同树 verbose 检查。

|命令|环境|退出|判断|跳过|证据|
|---|---|---:|---|---|---|
|`git status --short`|A|0|完成|—|原有 29 项修改，未跟踪目录展开后共 48 文件。交付另增本报告|
|`git branch --show-current`|A|0|完成|—|main|
|`git rev-parse HEAD`|A|0|完成|—|4ae2cc8，完整值见第一章|
|`git log --oneline --decorate -30`|A|0|完成|—|8 条提交|
|`git diff --stat`|A|0|完成|—|29 文件，+839 / −136|
|`git diff --cached --stat`|A|0|完成|—|空|
|`git ls-files -u`、`git branch -a --no-merged HEAD`、`git worktree list`|A|各 0|完成|—|无冲突、无可见悬置分支、一个工作树|
|`git apply --check -R -p1 /tmp/g06-baseline.DHmvwVJL/G06-fix.patch`|A|0|通过|—|只做反向可应用性检查，未应用补丁|
|`python3 tools/plan.py check`|A|0|通过|—|20 卡、57 场景、2 人工项，未运行网关业务|
|`python3 tools/plan.py status`|A|0|完成|—|G03–G07 未验收，G08 等待|
|`go vet ./...`|A|0|通过|—|无诊断|
|`go test -count=1 ./...`|A|0|通过|无|19 包，未启用实库标签|
|`go test -race -count=3 ./internal/store/...`|A|0|通过|无|1 包，1.323 秒|
|`go test -race -count=3 ./internal/pricing/...`|A|0|通过|无|1 包，1.696 秒|
|`go test -race -count=3 ./internal/provider/...`|A|0|通过|无|3 包，1.558 / 3.623 / 1.677 秒|
|`go test -race -count=3 ./internal/stream/...`|A|0|通过|无|1 包，2.509 秒|
|`make check`|A|0|通过|无|普通与 race 各 19 包，另跑 vet|
|`make smoke`|A|0|通过|无|真实进程 livez 200、readyz 503、chat 404、SIGTERM 退出 0，非法及占用端口按预期退出 1|
|`initdb`、`pg_ctl -w start`、`createdb gateway_ledger_test`、`psql -X -Atc` 版本及地址检查|B|各 0|通过|—|16.16，inet_server_addr() 为空|
|`make test-ledger`|B|0|通过|无|33 个顶层测试含 1 个迁移合同测试，43 组对账观测|
|`env -u TEST_DATABASE_URL make test-ledger`|A|2|预期拒绝|—|未给测试库时有明确错误，无空成功|
|`go test -race -v -tags=ledger_integration -count=3 -timeout=2m ./test/integration/ledger`|B|0|通过|无|99 次顶层通过，129 组对账，无 race|
|`go vet -tags=ledger_integration ./test/integration/ledger`|B|0|通过|—|带标签检查无诊断|
|`go test -count=1 -v ./...`|A|0|通过|无|143 个顶层测试，19 包|
|`go test -race -v -count=3 -timeout=120s ./internal/... ./testdata/stream`|A|0|通过|无|17 包、423 次顶层通过，含 provider 90、stream 99、跨卡 3、G03 48|
|`go vet ./testdata/stream`|A|0|通过|—|显式覆盖默认通配符忽略的目录|
|`go test -race -count=5 -shuffle=507 -timeout=120s ./internal/provider/... ./internal/stream/... ./testdata/stream`|A|0|通过|无|固定种子重排 5 包，各 5 轮|
|`GOTOOLCHAIN=go1.26.0 go test -race -count=1 ./internal/provider/... ./internal/stream/... ./testdata/stream ./internal/ports/... ./internal/store/... ./internal/pricing/...`|A，Go 1.26.0|0|通过|无|模块最低工具链 9 包|
|`psql -X -tAc` 资源检查、`pg_ctl -m fast -w stop`|B|各 0|通过|—|测试 schema、角色、其他连接、死锁分别 0/0/0/0，实例已停止|
|`git diff --check`|A|0|通过|—|跟踪文件无空白错误，未跟踪报告另行检查|
|`git diff --no-index --check /dev/null reports/G05-G07-regression.md`|A|1|预期存在差异|—|与空文件有差异，无空白错误输出|

`make check` 不跑标签实库和 `testdata/stream`，已显式补齐。当前 Makefile 未创建 `make e2e-h2`、`make test-recovery`、`make verify`，本轮未把它们作为必要验收命令。未跑付费供应商、生产数据库、H3/UDP、出站 H2、主备切换、跨主机部署、远程 CI、大规模性能及 24 小时长稳。

### 9.2 隔离探针

使用 git ls-files 列出的当前文件复制到临时目录，未修改任何已有测试断言。C 的测试文件仅在副本内，完整探针名用于界定本次证据来源，不能在正式树直接选择这些测试。可直接复建的账务反例见第八章。首次接线仅在测试回调内向现有方法传参，不实现路由服务、生产 Handler、G08 目录或 Makefile 目标。

下面表中 `PGTEST` 为节省列宽而代表命令前缀 `go test -race -tags=ledger_integration -v`，`PKG` 代表 `./test/integration/ledger`。替换这两项即为实际等效命令。所有用例用合成数据，G03 seed=31、Events=3。H2 是受信 TLS 的 httptest 测试服务器配 G04 共用 Handler，RGDrain 另用 tcp.New。临时 Handler 的 502/409 只检查可映射性。99 个原 ID 由服务端测试通道收集并与胜者比较，客户端只断言状态码，未对 409 响应体中的指针作断言。OpenAPI 错误正文、正式 GET、V22–V24 尚未交付。

|命令|环境|退出|判断|跳过|关键统计|
|---|---|---:|---|---|---|
|`PGTEST -run '^TestRGLink$' -count=1 -timeout=90s PKG`|C|0|通过|无|首轮 15 场景，逐例检查 ALPN、证书、接收、状态、金额、错项目查询与额度|
|`PGTEST -run '^TestRGLink$' -count=3 -timeout=120s PKG`|C|0|通过|无|45 个子例。每轮 100 同键各 1 成功、99 个 409，服务端冲突指针一致、1 POST。该例把测试入口 MaxActive 设为 100，其他限速保留|
|`PGTEST -run '^TestRGWire$' -count=3 -timeout=120s PKG`|C|1 → 0|夹具修正后通过|无|首次临时故障触发器字符串中美元引号错误，42601，其他 7 项每轮通过。只修临时 SQL 引号，最终 24/24 子例通过，包括实际 H2 主动断流、Flush 故障、终值对照、结算回滚|
|`PGTEST -run '^TestRGStale$' -count=3 -timeout=90s PKG`|C|1|**业务断言失败**|无|15 子例中 failed 失败 3 次，取消、过期抢占、真未发、补证对照共 12 次通过|
|`PGTEST -run '^TestRGRecover$' -count=3 -timeout=120s PKG`|HEAD 归档 + B|0|对照通过|无|三种执行终态共 9 次均允许可信免费补证|
|同一 RGRecover 命令|C|1|**兼容性断言失败**|无|CANCELLED 三次失败，UNKNOWN、FAILED 共 6 次通过|
|`PGTEST -run '^TestRG(Instances&#124;Crash&#124;Drain)$' -count=3 -timeout=90s PKG`|C|0|通过|无|9 次顶层通过，双池每轮接收 1，子进程在两个阶段分别按设计退出，活跃 H2 排空一次 DONE|
|`PGTEST -run '^TestRGMinimum$' -count=1 -timeout=90s PKG`|C|1|**反例确认**|无|两项均重现。首例三层实际冻结全零，次例 invalid state transition|
|`go test -race -count=1 -v -timeout=45s -run '^TestRGDefault$' ./internal/provider/openai`|隔离副本，仅回环|0|通过|无|默认 25.003 秒中止残缺 JSON，1 次物理接收|

RGLink 和 RGWire 在验证时固定了服务端部署、输入上界 2,000、输出上限 500、价目 p1 和两层账户。实际 G03 输出为合成值。先授权、一次 Open、同步使用 ReadStream、保存原流 Receipt、延迟交付 End，限时 3 秒独立持久化后再交付，最后补记投递结果。鉴权失败、错误正文完整性及真实跨项目 HTTP GET 仍由 G08 集成验证。RGWire 在 G04 包装上再加只用于注入终态 FlushError 的 Writer，实际网络断流用客户端 Context 和 Body.Close。没有把故障注入当作自然断网。三类负例均为状态或余额断言失败，未出现数据竞争报告。

### 9.3 性能、代码质量与可比性

在同一 Apple M2、Go 1.27.3、单 CPU 参数、无 race、250 ms、3 轮条件下取中位数。G06 修前使用摘要匹配的历史 provider 副本，复制同样基准输入，只省略当时不存在的 Event.Release。G07 缺完整旧源码，仅列本轮现值。G05 没有同名配对基准。Benchmark 命令主动只跑基准，普通用例在前述命令执行。

|实际命令|环境|退出|判断|跳过|
|---|---|---:|---|---|
|`/usr/bin/time -l go test -run '^$' -bench '^Benchmark(Frame&#124;Validate)$' -benchmem -cpu=1 -benchtime=250ms -count=3 ./internal/provider/sseparse ./internal/provider/openai`|G06 旧副本及当前副本|各 0|各 9 行测量|无|
|`/usr/bin/time -l go test -run '^$' -bench '^BenchmarkSSE$' -benchmem -benchtime=250ms -cpu=1 -count=3 ./internal/stream/...`|A|0|15 行测量|无|

|基准与输入|ns/op 修前 → 当前|B/op 修前 → 当前|allocs/op 修前 → 当前|
|---|---:|---:|---:|
|G06 Frame 小帧|106.2 → 80.12|240 → 80|2 → 1|
|G06 Frame 扩容|24,652 → 24,336|389,120 → 385,040|6 → 6|
|G06 Validate，3 KiB 文本|6,169 → 1,573|3,617 → 0|5 → 0|
|G07 SSE 16 B|— → 418.1|— → 224|— → 1|
|G07 SSE 256 B|— → 590.2|— → 480|— → 1|
|G07 SSE 4 KiB|— → 3,241|— → 4,864|— → 1|
|G07 SSE 64 KiB|— → 44,725|— → 73,728|— → 1|
|G07 SSE 高转义|— → 2,579|— → 1,024|— → 1|

- G06 两组命令实际/用户/系统 CPU 秒分别为 3.72/3.32/0.62 和 3.71/3.39/0.62，峰值 RSS 166,412,288 和 165,494,784 B。G07 为 5.20/4.93/0.44，169,590,784 B。均包含 go test 工具开销，不能推算线上 CPU、RSS 或吞吐提升。G07 报告提示小帧曾变慢，缺配对样本，不能独立计算增减比例。
- G05 没有新增全局数据库锁和跨网络事务。读取完整 usage_counts、每行状态触发器和争议分支检查会增加锁内工作。接入 LookupRequest、BindProviderRequest、RecordDelivery 后会增加短查询和池借还，后两者还会锁任务、请求和尝试。仅补记不重锁记账账户。双池三轮 EmptyAcquireCount 分别为 66/66、59/61、58/59，是连接池无空闲槽时的获取次数，不能当成数据库锁等待时间。实库测到两层阻塞链，死锁 0，未测锁等待 P99。
- G06 复用 Transport，不为每次请求创建 Client。快速 Validate 在小输入避免额外序列化，近边界仍会试编码，Open 再编码。入站供应商 JSON 的结构检查和 DTO 解码有两次遍历。快照读出复制小结构，SSE 扩容槽延长到解码后，JSON 槽延长到释放，未扩大槽数。普通 JSON 新增一个超时上下文和取消回调，Next 仍有进展期限和读中断回调。连接池空闲上限不能约束所有活跃连接。
- G07 使用实例原子额度、每流锁、按需注册的一次取消回调与关闭通知。没有新增生产者队列、逐事件后台写者、整块最大缓冲预分配、高频日志或覆盖所有请求的全局互斥锁。编码测量与输出两阶段，需转义仍二次扫描，JSON 扩容复制并双计容量。终止信用会降低极小额度下可并存流数，换来已提交流能写终点。128 流取消、阻塞读写和重复 Close 都有完成屏障，未采长稳 goroutine 曲线或 GC 尾延迟。

## 第十章　剩余问题与修改优先级

|优先级与归属|处理与风险|最迟时点和复验门槛|
|---|---|---|
|P1 · G05 主责、G02 合同、G08/G09 调用者 · JR-04 / RG-01|区分旧预占观察与获权者提供的未发证明。误释放可造成供应商成本无法入账|G08 前。第八章旧失败反例须被拒。正常未发仍可释放。用两个后端强制先后顺序，核对供应商接收、冻结、费用、流水、并发，不以四个零替代|
|P2 · G05/G09 · RG-02|为已取消的待核尝试提供受控后到证明路径。否则恢复者可能长期无法释放合法冻结|G08 前明示调用限制，G09 前验证原持有者缺席、冲突账单并发和重复补证。原证据不足始终不释放|
|P2 · G09/G12 · JR-07|进程在两次尝试间退出可能留孤立 RUNNING|G09 扫描无活跃尝试的过期请求，G12 开启切换前测双 worker、策略撤销、并发 Reserve 和截止。G08 不进入此状态|
|P2 · G08/G09 · JR-06、08|不完整快照、无关联号或检查点提交不明使自动匹配失效|G08 明确检查点、只读核验和待核告警，G09 对照外部行版本和异常队列。不得从最大用量或汇总金额推断实扣|
|P2 · G04/G08/G11 · JR-09|入口限速先于历史查询，配置变化和撤权须有明确语义|G08 在受控容量下验证同指针，另测过载 429 和撤权。G11 验证路由及价目轮换不破坏认证域|
|P2 · G06、G07 与后续性能负责人|已修的输入槽、正文期限、编码分配仍有容量边界|G08 验证共享预算和并发上限，G13 验证局部写期限，G16 再量化热点、长期持槽、微小写进展和 RSS|
|P3 · G08/G02 · JR-10|工厂只交出 Sink 接口可能失去主动释放能力|G08 工厂保留具体对象或绑定 Close，在构造成功后立即登记清理。首帧前失败、JSON 放弃、重复关闭后余额为 0|
|材料 · G06/G07 审查负责人及集成者|缺专项全文，G07 修前完整源码缺失，提交无法单独重建工作树|准入前核回两份原文，补查未转录事项。固定纳入未跟踪文件的集成版本并在该版本复跑。G07 缺历史基准只限制前后性能结论|

如发现已提前解冻的真实记录，应暂停相关自动终结、保留账务事件，按供应商账户、请求号和账单行做人工差异核验。不可用重发模型、改写历史或按 TTL 释放补救。本轮只见合成数据，未查询生产。回退时不让旧写者绕过新证据规则，不撤掉已生效的状态守卫。

## 第十一章　G08 开发建议

以下是阻断项关闭并由负责人解锁后的建议顺序。本次没有开始这些业务开发。

1. **先定可用能力和配置。** 复用 G04 共享 Handler、认证、摘要、权限检查以及 G05 认证域查询。固定一个服务端候选、部署、价格与输出硬上限。启动时确认 001 和 002 的状态守卫、连接池、适配器、共享输出预算及终值能力。配置不全维持未就绪。
2. **接通幂等、状态查询和单次授权。** 先查已有同域指针，未命中才执行 Validate、计算 H、Reserve。冲突统一映射 409 原指针，发布前再检查权限和 deadline。只有 BeginSend 确认成功才能 Open 一次。GET 复用 common.LookupRequest 和 GetRequest，跨域返回 404。先验证 V22 和 V24，默认容量下另测限速。
3. **从非流式到 SSE。** 保留具体 Ledger、原始 ReceiptStream 和可关闭的 Sink。单次 Open 后尽早绑定可信请求号，失败也读取 domain.Failure。原流交 ReadStream 后由其负责释放。SSE 首次可提交内容前 MarkStreaming，按事件同步 Emit。保存 End，独立读取 Receipt，根据最终可信度和固定价目计算费用。
4. **只让一个执行循环终结。** 区分客户端取消、上游超时和 Sink 触发的尝试取消。取消回调不调用 Finish。以独立限时清理 Context 先 Finish，确认后才交付 JSON 或 DONE。再补交付事实。写失败不改上游已完成的事实，提交不明不放行成功终点，已提交且还能写时只尝试一次错误事件。
5. **故障和排空先于验收。** 用真实受信 H2 验证 V22–V24、首正文前后取消、末次 Flush、用量矛盾、当次失败与取消并发、数据库回滚及丢确认、共享连接慢读、带账务 SIGTERM。停止准入后限时排空，最后回收空闲 Transport 和 PG 池。比对 HTTP 结果、上游接收记录、主库、余额与四个结果集。由 G08 建立自己的正式 e2e-h2 目标。

不重复实现协议解析、HTTP 重试、价格运算、账户锁、事件编码、第二套状态机或并发写者。G09 再做崩溃扫描、过期条件抢占、账单导入、可靠 outbox、补证和人工核验。恢复路径不得拥有再次生成能力。H3 属于 G13，应复用同一 Handler、身份和预算。

## 第十二章　最终准入判定

### 12.1 十五项准入条件

|编号|条件|结论与边界|
|---|---|---|
|1|所有确认 P0 解决|已知三项复验通过，依赖 002。专项材料完整性另受限制|
|2|所有确认 P1 解决|**不通过**，JR-04 剩余 FAILED 路径 3/3 复现|
|3|P2 评估与归属|已列明原有风险及新增 RG-02 的责任和验证时点|
|4|G05 V12–V15|通过，真实 PG|
|5|G06 V16–V18|通过，真实回环物理接收计数|
|6|G07 V19–V21|通过，实际 H2 及受控阻塞|
|7|Go Race|正式套件通过，隔离负例失败是业务断言，未见 race 报告|
|8|PostgreSQL 必要集成|正式套件通过，扩展验收出现资金错误，不能据此放行|
|9|无重复授权或扣费|已测竞争未见重复。另有明确漏记风险，见 RG-01|
|10|无明确协程泄漏|所测路径通过，非长期证明|
|11|无未受控缓冲增长|所测限额通过，不等同全进程 RSS 保证|
|12|无跨租户访问|已测认证域、同键异主体、错项目读取通过。正式 HTTP GET 待 G08|
|13|接口足够支持集成|**部分满足**，主链可编译运行，竞争免费终结不安全，需保留具体扩展|
|14|无需破坏现有契约即可组装|主路径已实证，可兼容修正阶段约束。不得在 G08 内规避存储检查|
|15|G03、G04 前置状态|已确认两卡均未登记验收。其模块回归通过，流程条件未满足|

### 12.2 独立结论与八项答复

**G05 BLOCK · G06 NEED_EVIDENCE · G07 NEED_EVIDENCE · 整体技术 NO_GO。** G06、G07 已识别技术用例通过，尚欠原始专项报告的全量比对。即使补齐材料，G05 的实测 P1 仍独立阻塞。**脚本准入未解锁**，G03–G07 都需要负责人独立验收。本报告没有登记或代替人工验收。

1. **上轮全部闭环了吗？** 没有。25 个可识别编号中 22 项已验证，JR-04、07、10 只部分闭环，两份专项全文缺失。
2. **修复引入了新问题吗？** 有。RG-02 使普通 Finish 不能关闭已取消待核尝试的后到免费证明。RG-01 是既有问题的未覆盖分支。
3. **仍有资金风险吗？** 有。旧失败可能错误释放并阻断后续费用，另有待核冻结长期占用风险。内部对账全零不能发现前者。
4. **仍可能重复模型调用吗？** 受测路径未见。非重放 Transport 和唯一授权有效，调用者重复使用 Open、代理重放及未来多候选误接线仍须防范。
5. **仍有泄漏与背压风险吗？** 已测真实停读、取消、预算压力和排空均回收。第三方 Writer 的局部写期限、极慢持续进展、长期占用与 H3 仍未证明。
6. **三模块现在可以进入 G08 吗？** 不可以。技术与任务流程两项均未满足。
7. **必须先做什么？** 首先修正 G05 免费终结的预期阶段和持有者语义，通过 RG-01 及正反锁序对照，明确 RG-02 的恢复责任。补齐 G06、G07 原文核查，确认包含 002 和未跟踪实现的可重建版本，再复跑并由负责人验收。
8. **解锁后最合理的顺序是什么？** 固定配置与认证域查询 → 幂等和单次许可 → JSON → SSE 与唯一终结 → 取消、持久化故障和排空 → 正式 H2 验收。当前不自动进入下一卡。
