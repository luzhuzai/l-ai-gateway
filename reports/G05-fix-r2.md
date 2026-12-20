# G05 第二轮专项修复 · JR-04 / RG-01、RG-02

## 基线及边界

- main，4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6。开始时已有 G03–G07 及 ports 等已修改和未跟踪文件，包括第一轮 G05 代码、测试和 002。修前 store、pricing、migrations、账本集成测试文件的 shasum -a 256 清单再取 SHA256 为 184dc42b84987267cb51ec03b374927568757ba3695e7b596f815378e190749d。保留原工作树。G02 已由负责人验收，G08 等待 G03–G07。
- 依据 AGENTS.md、G05 卡、账务与 API 文档、DDL、对账查询、G05-G07-regression.md 第八章、会话原始 G05-G07-joint-review.md 第 5.2 节、G05.md 和 G05-fix.md。第一轮关于 JR-04 的关闭结论不成立。
- 变更限于 internal/store、test/integration/ledger 和本报告。无公共契约、DDL、G06/G07/G08、依赖、CI 或进度修改。

## 修前证据

- 真实 PG 16.16 专用集群，原 make test-ledger 通过。先用两个运行角色连接池和 G03 回环真实 HTTP POST，经 G06 Open、ReadStream、Receipt 得到 1 输入、3 输出，固定价目每层应扣 26,000 纳美元。先绑定请求号，屏障暂停正常 Finish。旧观察者提交 FAILED、Unavailable、NotExecuted、NoCharge 后，实收和完成各 1，三层冻结和实扣均 0，任务并发 0，2 事件、6 分录。正常 Finish 报 invalid billing evidence，ApplyBill 报 invalid state transition，四组内部对账仍为 [0,0,0,0]。
- 扩至 3 种回执 × 2 种顺序 × 20 次。发送先赢时 FAILED、允许后备的 FAILED 各 20/20 错误解冻。CANCELLED 在普通 Finish 被拒，但另一连接直接调用 FinishAfterSend 也能解冻，20/20 失败。反序 60/60 通过。每组按奇偶各测 10 次早绑定与不早绑定。
- RG-02 先写 CANCELLED/PENDING，三层仍各冻结 8,000,000，任务并发已归零。新连接用原普通 Finish 补未执行且免费，返回 invalid state transition。仅凭这个方法的参数无法区分该回执与过时观察。

## 契约分析及最小接口方案

现有 ports.Ledger.BeginSend(ctx, lease) 只返回 error，Lease 在取得发送授权前即存在，Outcome 没有授权代次。相同参数加行锁只能串行执行。原 FinishAfterSend 仅选择内部模式，任何租约持有者都能选择。价格、请求号和状态均无法证明调用者身份。

G05 在具体存储层新增 BeginSendWithPermit。它只在原 BeginSend 确认提交后返回绑定本次 Ledger 和完整 Lease 的不透明能力，使用其 Finish 提交发送后可信未执行证明。数据库已有不可回退的状态边和唯一尝试，无需额外发放代次或持有跨网络事务。普通 Finish 与旧 FinishAfterSend 无权凭原租约解除已发放许可的冻结。恢复者使用单独装配的 NoChargeResolver，按内部证明编号从可信来源取证，不能通过普通终结参数自行断言权限。

如需统一抽象，建议 G02 另增窄接口 BeginSendWithPermit(ctx, Lease) (SendPermit, error)，SendPermit 只暴露 Finish(ctx, Outcome) error。G08 调用时二选一，不重复 BeginSend。G09 独立注入 ResolveNoCharge(ctx, Lease, EventID) error 及已认证的证明查询。G12 的后备准入使用同一凭据边界。具体类型可由装配层适配，避免 ports 依赖 store。本轮未改接口合同、未接入后续模块。

## 修改文件与授权边界

|文件|关键变化|
|---|---|
|internal/store/send.go|BeginSendWithPermit 复用原 BeginSend 的条件更新和提交，不执行第二次授权。SendPermit 私有字段绑定原账本和完整租约，按绝对时间比较截止。零值、空值、跨租约、抢占失败与提交不明均无权释放。没有全局表、内存锁或长期占用的会话|
|internal/store/finish.go|统一检查免费、未执行和拆分证明，覆盖全部目标状态及后备决策。原 FinishAfterSend 保留签名及发送阶段校验，已标记弃用，不再凭方法名授予免费释放权限。抽取 postFinish 共用条件更新、计费触发器与首次结束的并发归还|
|internal/store/nocharge.go|新增 NoChargeProof 与独立 NoChargeResolver。调用者只给租约和内部证明 UUID。由构造时固定的可信查询函数取证，交易前查询，整体 5 秒上限。持锁后核对证明、归属、阶段及矛盾事实。仅保存内部编号至已有 finish_meta 和对应 outbox，不记录供应商原文|
|test/integration/ledger/send_race_test.go|新增 G03 回环供应商、G06 JSON 回执、双池和 PG 阻塞顺序、逐阶段余额与事件、凭据错用和真实拨号拒绝测试|
|test/integration/ledger/nocharge_test.go|新增原连接池关闭后的独立补证、范围校验、已执行零元、用量、并发账单和等待取证期间的实扣测试|
|test/integration/ledger/{edges,settle,terminal,commit}_test.go|原有真实未发、后备、UNKNOWN 补证及取消用例改由提交成功的持有者报告。保留原计数、金额、状态和竞争断言，增加普通入口拒绝、丢失提交确认不返回凭据的检查|

## 状态转换与资金约束

|锁内状态|输入或来源|结果|
|---|---|---|
|RESERVED / HELD|合法发送前失败、取消，或到期且 ReleaseExpiredReservation 条件成立|FAILED 或 CANCELLED / RELEASED。各层解冻 H 一次，并发减一。只有满足原有后备规则的 FAILED 可保留请求 RUNNING，原尝试不可再发送|
|SENDING / HELD|仅凭旧租约提交未执行、免费、两者之一或带后备意图的旧结论|拒绝。请求 RUNNING、冻结 H、并发 1 和事件数均不变。已经绑定或尚无供应商号均适用|
|SENDING / HELD|持有 SendPermit 且有独立 NotExecuted + NoCharge|按合法失败或取消结束，只释放一次。凭据本身不代表没有费用|
|STREAMING 或已存执行、用量、计费证据|相矛盾的免费证明，包括原持有者和独立查询|拒绝，保留现状。SENDING 之后的结果不明不能按期限解冻|
|CANCELLED、FAILED、UNKNOWN / PENDING|缺费、缺证明、错归属、非可信入口|保留冻结 H、实扣不可见，已归还的并发不再改变|
|同上|获权执行者的可信证明，或独立核验未执行且免费，且无矛盾|保持原执行终态，PENDING → RELEASED，各层解冻一次。重放相同已核验证明不重记事件或刷新行版本|
|CANCELLED / PENDING|确认执行费用为零的版本化账单，或可信实际用量复价|保持 CANCELLED，PENDING → SETTLED。零额查询明确返回 0，实扣为实际金额。仅 ApplyBill 可按新版本差额更正|

所有扣费、解冻沿用任务、请求、尝试、租户、项目、任务账户锁序和同事务 outbox。独立补证不接受来自调用方的 Outcome、余额或目标状态。证明编号、租约、供应商账户、供应商请求号需逐项匹配。两侧均无请求号时仍须由可信来源明确绑定完整租约。计费入口仍按锁定价目与版本核验，不借免费路径表示已执行零费用。

## 实库与供应商交叉验证

环境为 darwin/arm64、Go 1.27.3、pgx/v5 5.12.0、PostgreSQL 16.16。新建独立 gateway_ledger_test 集群，仅开放私有 Unix socket，禁用 TCP。每例新 schema 和运行角色，两个独立池用 pg_backend_pid 核对不同会话。G03 仅绑定回环，固定 Seed 505、Events 3，实际 G06 适配器发 POST，未访问外部供应商。每组单独读取 gateway_requests、attempts、三层 budget_accounts、按账户汇总的 budget_postings、outbox、任务三计数及供应商记录。

|旧观察者的回执|发送先赢，修前|发送先赢，修后|释放先赢，修后|
|---|---|---|---|
|FAILED / FAILED|20 次普通入口误释放|20/20 通过|20/20 通过|
|CANCELLED / CANCELLED|20 次旧 FinishAfterSend 误释放|20/20 通过|20/20 通过|
|FAILED / RUNNING 允许后备|20 次普通入口误释放|20/20 通过|20/20 通过|

表中每列为一次完整 TestJR04 的数据。最终 make test-ledger 和三轮实库 race 共 480 次交错，失败 0。每轮发送先赢的 60 次均实收且完成 1 次，释放先赢的 60 次均实收 0 次。合计 240 次本机模拟完成，不计修前、开发中单项或其他测试。

- **A**　观察端读取 RESERVED/HELD，执行端实际取得 BeginSend，回环记录第 1 笔完成，HTTP 请求号 fake-1，JSON 有一个结束事件及可信最终用量。通道屏障在网络结束后暂停正常 Finish，不持有交易。旧观察、旧 FinishAfterSend、过期抢占及拆分的否定证据均被拒。请求 RUNNING、尝试 SENDING、HELD，每层冻结 8,000,000、实扣 0，1 事件、3 分录，任务计数 1/1/1。放行后请求及尝试 SUCCEEDED、SETTLED，每层实扣 26,000、冻结 0，2 事件、6 分录，计数 1/1/0。第 1 版确认 26,000，第 2 版改为 28,000，每层只追加 2,000。重复旧失败、正常回执、两版账单各三次，最终 4 事件、12 分录，仅一次初结、两次版本更正、无 RELEASED 事件。各层只有一次负冻结分录。
- **B**　测试管理员锁住任务行，先观察到释放方在等待，再用 pg_locks 和 pg_blocking_pids 确认两个后端形成等待链后放行。合法释放先提交，原尝试后续 BeginSend 和重试均失败。各层冻结与实扣均 0，1 请求、1 尝试、2 事件、6 分录，计数 1/1/0。允许后备的形态仍为 RUNNING，不为原尝试重发。
- **补证**　关闭原连接池，用独立池对 CANCELLED、FAILED、UNKNOWN 待核各并发 8 次可信补证，只有 1 个 RELEASED 事件，各层净额 0，3 事件、9 分录，重复后 xmin 不变。检查证明 ID、租户、尝试、金额、账户、请求号、缺失和矛盾证据。原执行者的空凭据、跨尝试或租户、丢失提交响应、STREAMING 后否定证明均不能解冻。真实本地拨号失败由 G06 返回未执行且免费，合法执行者重放只释放一次，实收为 0。
- **取消与修订**　费用未知保留 8,000,000 冻结，活跃并发已经归零。已执行的权威零额与实际用量分别得到 SETTLED(0) 和 SETTLED(5,400,000)。锁队列分别强制补证或账单获胜，另一方报冲突。账单先到时再用 6 个调用者竞争补证与修订，最高版实扣 4,000,000。两种顺序每层各解冻一次。另将查询阻塞在事务前，池占用为 0，先结算再返回的免费证明被拒。
- **内部对账**　实际运行 contracts/reconcile.sql，检查事务首尾和四个 SELECT。上面各健康样本四项均为 [0,0,0,0]。TestReconcile 用 3 请求、3 尝试、5 事件、13 分录作健康基准，破坏余额、层级、任务计数和事件归属分别检出 [1,0,0,0]、[1,3,0,5]、[0,0,1,0]、[0,0,0,3]。修前误解冻也能内部对平，因此另核实供应商接收、完成、请求号、用量、价格、初扣与修订差额。

## 命令与退出码

以下命令在仓库根执行。实库测试须设置 TEST_DATABASE_URL，指向本机隔离 PG16 的 gateway_ledger_test，测试管理员须能建立测试 schema 和角色。依赖使用本地缓存，GOPROXY=off，GOFLAGS=-mod=readonly。

|命令或阶段|退出码及证据|
|---|---|
|git status --short --untracked-files=all、git rev-parse HEAD、python3 tools/plan.py check、python3 tools/plan.py status|各 0。20 卡、57 场景、2 项人工验收。HEAD 未变|
|initdb、pg_ctl start、createdb gateway_ledger_test、psql 检查版本及连接|各 0。修前 make test-ledger 退出 0|
|go test -race -count=1 -tags=ledger_integration -run '^TestJR04$/^failed$/^send_first$/^00$' -v ./test/integration/ledger|修前 1，复现已完成但误解冻，修后由全套覆盖|
|go test -count=1 -tags=ledger_integration -run '^TestJR04$' -timeout=2m ./test/integration/ledger|修前 1，60 次失败。修后额外加 -race 退出 0。自审增加拆分 NotExecuted 用例单跑再现 1，补齐授权后复跑全套 0|
|go test -count=1 -tags=ledger_integration -run '^TestRG02LateProof$' -v ./test/integration/ledger|修前 1。修后保留普通入口拒绝断言，增加独立可信来源成功及幂等断言，退出 0|
|授权收紧后的定向回归|初次测试输出 FAIL，旧用例用裸租约模拟合法发送者，SubsequentAttempt、PendingRelease、FallbackClose、OwnerCancellation 被拒。改成实际获取凭据并添加无权入口拒绝断言，连同 PermitOwnership、OwnerDialFailure 加 -race 退出 0|
|补证测试编译及实库调试|新增类型前编译 1。TestNoChargeScope 首轮 1，原因是请求号尚未绑定，先被归属检查拒绝。补充绑定前拒绝与绑定后仍在 HELD 的两项断言，再跑三轮 0|
|go test -race -tags ledger_integration -run 'Test(RG02LateProof&#124;ProofLookupBeforeLock&#124;ProofBillRace&#124;PermitOwnership&#124;OwnerDialFailure&#124;CancelledSettlement&#124;NoChargeScope&#124;CommitUnknown)$' -count=10 -timeout=2m ./test/integration/ledger|0，8 个专项测试十轮通过|
|go vet ./internal/store/... ./internal/pricing/...、go vet -tags ledger_integration ./test/integration/ledger|各 0|
|make test-ledger|0，41 个顶层测试，无跳过。V12 为 16 连接、1 预占、99 冲突、1 发送授权。V13 三层竞争、V14 重复及乱序修订、V15 两种回滚均通过|
|go test -race ./internal/store/... ./internal/pricing/...|0。另加 -count=1 复跑 0|
|go test -race -count=3 -tags ledger_integration -timeout=2m ./test/integration/ledger|0，完整 PG 三轮均通过，无数据竞争报告|
|python3 tools/plan.py check、git diff --check、git status --short、gofmt -l 本轮 Go 文件|各 0，格式无输出。新增文件另外检查空白。保留工作树中并行出现的 G06/G07 证据报告|
|psql 核对资源、pg_ctl stop|各 0。测试 schema、测试角色、其他连接、死锁数均 0。已停止本轮专用实例|

## 剩余风险和未完成事项

1. SendPermit 只证明当前进程持有成功提交的授权，不能证明外部是否执行。不得把该对象交给观察者。真实未发证明由可信适配器提供，缺失时保留待核。独立查证在本轮使用合成记录，生产证明源的认证、不可变记录、撤销与审计仍须由 G09 及合同负责人落实。证明和账单冲突时保留先落库的结果并向调用者报错，需转人工核验，不能自动覆盖。
2. 本轮保证 G05 方法的权限和事务语义。原始运行角色仍有部分业务列写权限，数据库不能证明外部事实。持有数据库直接写权限的进程、伪造外部证明或泄露发送者凭据不属于已验证的保护范围。未擅改 DDL。升级需排空所有旧写者，避免旧程序仍以裸租约终结。
3. 复测需包含未跟踪的 G05、G06、测试及迁移文件。未执行远程 CI、生产库检查、真实付费请求、H2/H3 全链路、恢复服务或 G08 准入复判。未开发 G06/G07/G08，未改进度、执行 accept、提交或推送。

## 回退

遇到误释放、授权不明、外部执行差异或对账非零，先停相关自动终结和新准入，保留尝试、账单版本、证明编号、outbox 及分录。可先停用独立解析器，待核保持冻结。应用回退应在排空写者后进行，不能重新放开旧进程的无凭据发送后解冻路径。无数据库结构需要回滚。按账户、请求号、账单行和版本逐项对照供应商完成记录，运行四组对账。已错误 RELEASED 的旧账单另行人工核验，禁止重发、重写流水或按 TTL 清除。确认差异处理完毕后再恢复。

## 结论

**READY_FOR_RETEST**。G05 的 JR-04 / RG-01 和 RG-02 已具备独立复测条件。G08 继续遵循现有 NO_GO 和负责人准入流程。
