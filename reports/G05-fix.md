# G05 · 预算与幂等事务缺陷修复

**READY_FOR_REGRESSION** · 2026-12-19。G05 可进入受控联合回归。未执行 accept，未开始 G08、G09。以下 FIXED 仅覆盖 G05 的存储职责，跨模块验收条件见第 11、13 节。

## 1. 修复前基线

- main，4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6。git log --oneline -15 共 8 个提交，依次为 4ae2cc8、35432ae、845af55、be30aaf、91e36ee、ded4d0b、358affb、95bbceb。M1，G02 已由负责人验收。计划检查通过，20 卡、57 用例，G01/G02 已验收，G08 未解锁。
- 起点为脏工作树。internal/store/{finish,finish_test,send}.go、test/integration/ledger/{locks,reconcile,settle}_test.go、reports/G05.md 已修改。另有 access、auth、testprovider、G03/G04 报告的修改和 provider、stream、testdata/openai、G06/G07 报告未跟踪。全部保留。修复前 store、pricing、migrations、ledger 测试文件的 shasum -a 256 清单再取 SHA256 为 a3e0f935caf7c349eae3cdd3cf596df89268ba41a38a677094f465a6c43670a1。
- 两份评审取自会话完整原文 G05-independent-review.md 第 5、6 节及 G05-G07-joint-review.md 第 5、8 节，仓库 reviews/ 无副本。以下保留原编号。专项与联合分级不同时优先处理较高级别。
- Go 1.27.3，darwin/arm64，PG 16.16。新建本机独立集群，禁 TCP，只用私有 Unix socket 和 gateway_ledger_test。每例随机 schema 与非所有者角色，合成数据、固定业务 ID、无真实上游。修复前 make test-ledger 退出 0。

## 2. 原始问题与处理清单

|原编号|等级及问题|源码与根因|复现|G05 归属及公共接口|修复方案|回归|状态|
|---|---|---|---|---|---|---|---|
|G05-P0-001 / JR-06|P0 / P2 快照倒退或丢失|internal/store/send.go、finish.go 只查有无用量，补证和结算各取一端|实库|是，无|锁内按输入输出维度核对累计证据|TestUsageHistory、TestProcessRace|FIXED|
|G05-P0-002 / JR-05|P0 / P1 无版本账单绕过去重|internal/store/finish.go 的 Finish 不含行与版本|实库|是，收紧输入，无签名变化|拒绝此入口，统一 ApplyBill，保护旧账|TestBillEntrance|FIXED|
|G05-P0-003|P0 再次授权|migrations/runtime.sql 授权状态列，001 只检查行组合|实库|是，新增迁移|数据库校验状态边|TestStatusGuard、TestProcessRace|FIXED|
|G05-P1-001 / JR-03|P1 交付结果与 ID 丢失|internal/store/finish.go 终态重放直接返回|实库|是，G02 可增交付子接口|单调补记，只更新非计费列|TestDelivery|FIXED|
|G05-P1-002 / JR-05|P1 拆分矛盾证据|internal/store/finish.go 的 ApplyBill 未核对已知未执行|实库|是，无|锁内统一拒绝冲突|TestExecutionConflict|FIXED|
|G05-P1-003 / JR-07|P1 / P2 后备间隙无法收口|internal/store/finish.go、reserve.go 释放后忽略关闭请求|实库|是，G09 扫描及 G12 编排另属后续卡|请求锁内核对最后尝试，阻断取消后准入|TestFallbackClose|FIXED|
|JR-04|P1 旧观察释放新许可|internal/store/finish.go 无预期阶段|实库|是，恢复者归 G09|锁内条件取消，区分发送者证明|TestReservedRace、TestExpiredReservation|FIXED|
|JR-08|P2 终结前丢关联号|internal/store/send.go 只写状态|静态及编译失败|存储是，G02/G08/G09 接线另定|可选的 ID 持久化操作|TestProviderCheckpoint|FIXED|
|JR-09|P2 策略失效时无法恢复原 ID|internal/store/reserve.go 只有准入内查询|静态及编译失败|存储是，G04/G08/G11 负责鉴权和接线|独立同域只读查询|TestLookupRequest|FIXED|

公共边界遵循联合评审 A–G 分工。未授权修改 internal/domain、internal/ports、contracts、G06、G07。G02 可另增按 Lease 记录交付、条件释放、关联号检查点、按认证 Request 只读查询的窄接口。G05 先提供具体实现，保留现有 Ledger 接口。JR-01、JR-02、JR-10 非 G05 所有，不能在账本推断终值、重排取消或关闭 Sink。

## 3. 已确认的根因与处理原则

1. 锁内原来只读用量是否存在，复价只能证明本次金额算对。现在取出完整累计快照，分别比较输入和输出。完全相同或过时的无金额快照不会冲掉已有用量。对已有快照只接受逐项不降的可信更新，保存整份新快照，不相加。带价倒退、维度交叉或无可信依据的增长返回 ErrInvalidEvidence。已结清金额的调整只走账单。未见终值时由上游保留金额缺失。
2. 普通 Outcome 无法携带账单行和版本。Finish 和 FinishAfterSend 都拒绝 VerifiedBill。ApplyBill 要求已结束、账户和请求号匹配、明确行与非负修订号。同行跨尝试由唯一键仲裁，旧版本只读，同版不同金额拒绝，新版本按 D−C 追加。NotExecuted 与用量、执行或账单相冲突时保留原账，无论提交顺序。真实超预占仍入账。
3. 旧 CHECK 只管一行的最终组合。新增数据库状态边检查，防止回退后重新授权。过期释放只认锁内 RESERVED/HELD 和数据库截止。普通取消携带免费证明不能跨过新取得的 SENDING。唯一发送者确证未发、无费的取消可显式走 FinishAfterSend。已 STREAMING 不接受未执行证明。
4. 执行、计费、交付分别处理。终态回执补 ID 只允许从空到确定，冲突报错。取消、提交和失败位只从假到真，分别保留安全原因与账单原因。仅补事实的 UPDATE 不命中记账触发列，重复回执不更新 xmin。请求锁与后备准入共用，前次失败已释放、请求仍 RUNNING 且没有后继时才允许关闭。若下一次预占先赢，旧关闭命令失败。

## 4. 实际修改文件与关键函数

|路径|本轮变化|
|---|---|
|internal/store/send.go|lockLease 读取 usage_counts，BindProviderRequest 在 SENDING 或 STREAMING 保存首个稳定 ID。校验 1–256 字节、合法 UTF-8、无控制字符和首尾空白|
|internal/store/finish.go|classify、receipt、finish、ApplyBill 处理上述证据与状态约束。新增 FinishAfterSend、ReleaseExpiredReservation|
|internal/store/receipt.go|新增 Delivery、RecordDelivery、closeFallback、supplement、writeSupplement。只持久化列举的原因码，保留 JSONB 已有账单扩展字段|
|internal/store/reserve.go|validIdentity 共用认证域及摘要检查。LookupRequest 使用普通 SELECT。Reserve 仍用 FOR UPDATE，唯一冲突回滚后另开短事务重读|
|migrations/002_ledger_guards.sql|新增 attempt 和 request 的更新守卫|
|internal/store/receipt_test.go、internal/pricing/pricing_test.go|最低费相同时的旧快照、可信度、原因及整数对照|
|test/integration/ledger/{database,ledger,edges}_test.go|拆分 001 和完整升级夹具，复用隔离检查及运行角色。保留原第二尝试确证零断言，增加拒绝无版本零、待核保留冻结和版本 0 初结的检查|
|test/integration/ledger/{evidence,terminal,checkpoint,commit,process}_test.go|新增实库证据、终结竞争、恢复指针、提交故障与双进程锁测试|

原有 finish_test.go、locks_test.go、reconcile_test.go、settle_test.go 及 reports/G05.md 的未提交改动保留，未计入本轮新增。未改价格实现、旧迁移、公共目录、依赖、Makefile、CI、其他模块及进度。工作中出现并行的 G06/G07 修复记录和样本。实库套件完成后又观察到 internal/ports/resume.go 的外部改动。本轮未写这些文件，见第 11 节。

## 5. 数据库迁移

- 在所有者控制的 schema 中，已有 001 时只运行一次 002。新装先 001、再 002，按原 runtime.sql 赋权。002 使用单事务和 5 秒 lock_timeout，不扫表回填，不重写历史分录，不新增运行角色权限。现有合法状态写入、同态补记及版本补差仍可使用。
- 数据库拒绝非法状态边、替换已绑定的请求号或账单行，以及旧进程写入无版本 VerifiedBill。历史上已结清但 proof=3 且 bill_revision 为空的行保留原额，拒绝自动追加版本或抹去来源。应按供应商原始明细人工核对后另行审批处理。历史数据是否存在此类记录未在生产查询。
- TestUpgradePopulatedLedger 在 001 实际建立一笔历史实扣和一笔在途冻结，升级前后均为 2 请求、2 尝试、3 事件、6 分录，各层冻结 8,000,000、实扣 4,000,000。旧写法被拒后在途尝试仍正常结算，实扣 9,400,000，4 事件、8 分录。建议先停旧账单入口并排空旧写者，再应用迁移和新版本，避免旧代码绕过 Go 层的快照比较。

## 6. 修复前后对照

|原编号|修复前实测|修复后实测|
|---|---|---|
|G05-P0-001 / JR-06|旧的 1,900/100 和相同总量的 2,000/100 均可覆盖 1,900/200。正序补证停在总量 2,000|两种错误回执均拒绝。先留 8,000,000 冻结，GET 显示 2,100 且金额缺失。完整回执每层实扣 5,400,000，3 事件、9 分录|
|G05-P0-002 / JR-05|无版本 4,000,000 被接受。升级自审另发现旧进程仍可给历史无版本账单写入第 3 版|拒绝无版本入口和旧进程覆盖。两个尝试争同一账单行仅一胜者，4→3 留第 4 版，合计冻结 8,000,000、实扣 4,000,000|
|G05-P0-003|普通角色回写 RESERVED 成功，第二次 BeginSend 返回 nil|回退 SQLSTATE 23514，第二次授权失败。双进程排队仅一许可|
|G05-P1-001 / JR-03|JSON、DONE 晚补三项标志均未命中，后到 ID 丢失|同态补交付和独立补记均成功，ID 可匹配账单。与修订竞争仍保留原因及三项标志，最终 6,000,000，3 事件、9 分录|
|G05-P1-002 / JR-05|先未执行后计费、反序及并发均可双成功|第二份冲突事实被拒。先未执行保留 8,000,000 冻结，账单先到保留 9,000,000 实扣|
|G05-P1-003 / JR-07|后备超预算或取消后仍能预占，后继已在途时关闭也返回 nil|关闭先赢则 1 步、1 尝试、0 并发，再准入失败。后继先赢则 1 步、2 尝试、1 并发，旧关闭失败|
|JR-04|BeginSend 后旧取消返回 nil，竞争可双成功|两种排队顺序下许可和释放互斥。过期 SENDING 仍冻结，真实费用可入账。过期 RESERVED 重复三次只解冻一次|
|JR-08 / JR-09|旧版本没有相关方法，调用测试编译失败。原集成链尚未创建，无法构造真实 G08 故障|单独验证持久 ID、错 ID 拒绝、无 ID 待核、两租户同键并存、无路由配置读取、错主体与异体不泄露 ID。未声称完成端到端接线|

## 7. 新增回归测试与复查方法

- TestProcessRace 启动同一 Go 测试二进制的独立进程。父子进程使用不同 PG 连接，观察 pg_locks 和 pg_blocking_pids 的两级等待链后才释放任务行。分别竞争同一发送许可和先补较大快照、后提交旧价。TestReservedRace 也强制两种获锁顺序。未依赖 sleep。
- TestCommitUnknown 在测试连接的 AfterNetConnect 包装读取，在服务器返回 COMMIT 时切断连接。Reserve 不交付租约，重读指向胜者。BeginSend 未获确认，不能再次授权。Finish、账单初结、冲正丢失确认后重放仍只登记一次。最终 2 请求、2 尝试、5 事件、15 分录，每层冻结 8,000,000、实扣 3,000,000。故障池只有一个槽，每次断连后可重新借出，归还后占用为 0。
- TestCancelAndSettle 并发提交取消和同一执行终态的可信费用，只有一次解冻、一次结算。TestOwnerCancellation 并发三次已证实未执行免费，仅 2 事件、6 分录，余额和占用归零。TestDeliveryOnly 检查错误租约、首次提交及非枚举文本过滤。测试模拟最后一次写的事实，不执行 H2 或真实 Flush。
- TestCumulativeEvidence、TestReceiptReasons、TestExtremeTariff 补足最低费下同价异量、原因保留以及 36 组 math/big 整数对照。沿用原定价测试复核分项向上取整、最低费、负值、价目到期与最终 int64 溢出。当前价目只有输入和输出两个互斥维度，没有可独立扣费的缓存或推理字段，未引入虚构费率。

## 8. V12–V15 工程验证

共同命令为 make test-ledger 及带 ledger_integration 标签的三轮 race，均退出 0。每项在这四轮中失败 0/4。全为真实 PG 和合成凭证，物理供应商调用均为 0。金额按每层 USD nanos 计，不把层间金额相加。

|用例|实测证据|结果|
|---|---|---|
|V12 TestV12SameKey|16 连接、100 同键同体，1 请求、1 尝试、99 个原 ID 冲突，100 次 BeginSend 只有 1 个许可。异体拒绝。1 事件、2 分录，冻结 8,000,000、实扣 0|PASS|
|V13 TestV13TaskRace|12,000,000 余额并发两笔 8,000,000，仅 1 请求、1 尝试，另一个预算不足。三层冻结一致、实扣 0。1 事件、3 分录，任务计数 1/1/1|PASS|
|V14 TestV14Revisions|1 请求、1 尝试，3 个结算回执，修订 1、4、4、3、2，再重放原回执并拒同版异额。冻结 0，第 4 版实扣 4,000,000，4 事件、12 分录，三层各一次解冻|PASS|
|V15 TestV15Rollback|末层差 1 拒绝后请求、尝试、事件、分录和计数均 0。写分录后注入 LG099，原 1 请求、1 尝试和 8,000,000 冻结完整保留，实扣 0。撤故障重试后冻结 0、实扣 5,400,000|PASS|

## 9. 命令与退出码

Go 模块声明 1.26.0，pgx/v5 5.12.0，shopspring/decimal 1.4.0。使用本地依赖缓存，GOPROXY=off、GOFLAGS=-mod=readonly。实库命令均指定 TEST_DATABASE_URL 指向本轮新建的本机专库，缺配置负测除外。重跑时需用有建角色、建 schema 权限的隔离 PG16 测试管理员连接 gateway_ledger_test，测试交易经 SET ROLE 执行。

|命令或阶段|退出码与结果|
|---|---|
|git status --short、git branch --show-current、git rev-parse HEAD、git log --oneline -15|各 0，见第 1 节|
|python3 tools/plan.py check、python3 tools/plan.py status|各 0，G05 可开始，G08 等待 G03–G07|
|initdb、pg_ctl start、createdb gateway_ledger_test、psql 版本和本机连接检查|各 0，PG 16.16|
|go test -count=1 -tags ledger_integration -run 'Test(UsageHistory&#124;BillEntrance&#124;StatusGuard)' ./test/integration/ledger|修前 1，加入修复并连同 SubsequentAttempt、V14、Pending 重跑 0|
|go test -count=1 -tags ledger_integration -run 'Test(Delivery&#124;ExecutionConflict&#124;FallbackClose&#124;ReservedRace)' ./test/integration/ledger|修前 1，修后含 Pending、V14、Subsequent 定向回归 0|
|go test -tags ledger_integration -run 'Test(ProviderCheckpoint&#124;LookupRequest)' ./test/integration/ledger|新增方法前 1，修后连同 UniqueLoser、V12、ScopeAndLimits 重跑 0|
|go test -tags ledger_integration -run 'Test(ExpiredReservation&#124;UpgradePopulatedLedger)' ./test/integration/ledger|新增过期接口前 1，修后 -count=3 为 0。加旧进程覆盖历史账测试单跑再现 1，补数据库守卫后与 ReservedRace 三轮 race 为 0|
|go test -race -count=3 -tags ledger_integration -run TestCommitUnknown -v ./test/integration/ledger|初版夹具两次 1。首次未带 -race，在异步销毁时过早检查占用，改为重借唯一池槽作屏障。第二次两笔冻结总额 16,000,000 超过夹具 12,000,000，改为恰好覆盖两笔后 0。未放宽产品预算判断|
|go test -tags ledger_integration -run 'Test(ProcessRace&#124;ReservedRace)' -v -count=2 ./test/integration/ledger|0，双进程与两种顺序均通过|
|go vet ./internal/store/... ./internal/pricing/...、go vet -tags ledger_integration ./test/integration/ledger|各 0|
|go test -race -count=3 ./internal/store/...、go test -race -count=3 ./internal/pricing/...|各 0，分别三轮|
|go test -race -count=1 ./internal/domain/... ./internal/ports/...|0。观察到并行端口改动后追加 ./internal/store/... ./internal/pricing/... 一起复跑也为 0。此前 make check 与 PG 结果对应各自执行时的工作树|
|env -u TEST_DATABASE_URL make test-ledger|2，预期拒绝，无空成功|
|make test-ledger && go test -race ./internal/store/... ./internal/pricing/...|0，最新套件 33 个顶层测试，含迁移合同检查|
|go test -race -count=3 -timeout=2m -tags ledger_integration ./test/integration/ledger|0，最终 3/3，无 race 报告|
|go test -race -tags ledger_integration -shuffle=505 -count=10 -timeout=2m -run 'Test(ReservedRace&#124;ExecutionConflict&#124;FallbackClose&#124;Delivery&#124;UsageHistory&#124;BillEntrance&#124;CancelAndSettle&#124;CommitUnknown)$' ./test/integration/ledger|0，追加双进程测试前对 8 个竞争及故障场景固定种子重排，失败 0/10|
|make check|首次 2，普通和 race 测试通过，vet 在当时的 internal/stream/cancel_test.go:108 报取消函数未覆盖全部路径。并行工作树随后变化，再跑 go vet ./... 和 make check 均 0。未写 G07|
|git diff --check、git status --short、gofmt -l 本轮 Go 文件|各 0，格式无输出。新增文件另检行尾空白|
|psql 检查 pg_namespace、pg_roles、pg_stat_activity、pg_stat_database，pg_ctl stop|各 0。测试 schema、测试角色、其他连接、死锁计数均为 0，专用实例已关停|

## 10. 资金一致性与事务自审

- 直接用 pgx 执行 contracts/reconcile.sql，校验 BEGIN、四个 SELECT 和 COMMIT，逐项读取行数。TestReconcile 的健康基准有 3 请求、3 尝试、5 事件、13 分录，含 HELD、PENDING、SETTLED。每次注入前均为 [0,0,0,0]。该组租户与项目各冻结 16,000,000、实扣 5,400,000，任务冻结 8,000,000、实扣 5,400,000。
- 四组顺序为余额与分录、账户层数、任务计数、事件归属。独立破坏余额得到 [1,0,0,0]，缺项目层 [1,3,0,5]，任务错计数 [0,0,1,0]，事件错归属 [0,0,0,3]。错账仅在各自合成 schema 内生成。
- 保持 READ COMMITTED。先无锁定位不可变关联，再按任务、请求、尝试、租户、项目、任务账户持锁并重查租约。TestCancelAtLastAccount 在末层阻塞时对父层 NOWAIT 均得到 55P03，取消后无残余。TestUniqueLoser 验证唯一索引等待及回滚重读。运行角色仍不可改流水、余额与 outbox。
- 逐项复读 Reserve、BeginSend、MarkStreaming、Finish、ApplyBill、GetRequest 与新增代码。改写沿用 changed 校验单行，补证不变更计费列，首次终结才归还并发。事务内不跨模型 I/O，无网络重试。调用上限 5 秒，失败回滚独立 1 秒。提交错误原样返回，不能据此重发。只读查询不发放权限。普通回执不会改写既有 outbox，晚到交付事实以 attempts 为准。
- 重新核对金额中间值使用任意精度十进制，最后检查 int64。账户累计超 bigint 时 PG 回滚，TestBillOwnershipAndOverflow 验证原余额保留。超 H 的真实账单按原规则入账并标记 over_reservation，超限拒绝新预占。重复回执与冲正不重扣次数或重复解冻。

## 11. 剩余问题、范围和未执行测试

|原编号及状态|剩余风险、归属与原因|最小差异及复验|
|---|---|---|
|JR-01 P1 DEFERRED|G02/G06 负责最终用量来源。internal/domain/event.go 的普通 Usage 数值本身不能证明终值，误把中间量当最终值会提前解冻|由公共合同负责人定义可选终值和可信来源，区分未知、零、重复终值及下降。重跑评审 A/B 向量。G06-fix 记录了适配器侧变化，本轮未联合验收|
|JR-02 P1 DEFERRED|G02/G06 负责取消与完成裁决。评审时 internal/ports/resume.go 在 Next 后遇取消会漏掉终点或 Failure。收尾时并行补丁已保留类型化 Failure，正常返回 End 与取消重叠的证据仍需联验|公共端口保留已确定的完成快照和类型化失败。用同步屏障复查 JSON 已完成、SSE End 与先取消的顺序。G05 无权重排 ReadStream|
|JR-03、JR-04、JR-06、JR-07 后续接线 DEFERRED|G02/G08 需约定唯一发送者与终结者。G09 需扫描 HELD、PENDING 和无活跃尝试的超期 RUNNING。G12 才负责后备编排。未接线前崩溃仍可能留冻结或请求悬空|已提供 G05 操作。按第 13 节决定可选端口。恢复者仅允许锁内按期释放 RESERVED，SENDING 不补发。交付可靠通知如有需求须另设非计费事件|
|JR-08、JR-09 接线 DEFERRED|G08/G09 尚未在已知稳定 ID 时调用检查点，崩溃前可能失去关联。G04/G08/G11 尚需保证策略切换时已授权同域查询语义|加入可选检查点和只读查询，复测检查点两侧崩溃、授权撤销、过载和配置轮换。不得绕过认证、授权及限流|
|JR-10 P3 DEFERRED|G02/G07/G08 的 Sink 生命周期。internal/ports/ports.go 的 Sink 不含 Close，提前退出可能占用缓冲|工厂保留具体 Sink 或清理函数，构造后保证关闭。非 G05 写入范围|

- G05 的已知反例已通过。仍有外部证据和真实账单匹配风险。若从未提交较大快照却把旧快照标为最终可信，账本无法从数字判断来源。旧账单版本不明、矛盾证据、缺少上游 ID、仅有汇总发票或总额超范围时应停止自动处理并告警核验。四组内部对账无法独立检测外部凭证错误。
- 现有 Reservation 只给出 H。存储能查最低可行界，无法独立还原完整模板、缓存最贵情形、输出硬上限及候选绑定。需由受信调用方计算并固定。若要求存储独立验证，由 G02 补输入上界和硬输出上限或可信报价引用。保持单周期账户绑定，避免跨期错冲。
- 未执行真实供应商请求、生产库操作、远程 CI、生产热行容量与 P99 压测、PG 主备切换或分区演练。未开发 G08/G09，未执行 V22–V27 全链路和恢复服务。故障注入覆盖提交确认丢失及事务内中止，不代表磁盘或异步复制故障。未执行 accept、提交、推送、合并、发布或改进度。

## 12. 回滚与核账

1. 迁移执行失败时回滚该事务，检查 owner、search_path、同名对象和锁等待。确认未部分安装后在低峰重新执行。旧数据、分录、outbox 和原权限保留。
2. 发生重复许可、未知提交、意外解冻、冲突证据或对账非零时，暂停相关写入及新准入，保留租约、版本和事件。优先回退应用至兼容版本并保留 002，禁用无版本账单和多尝试。不得让旧写者自动接管有争议的待核尝试。
3. 若确需撤销 002，应先停止所有写者，在同一事务按依赖顺序撤销仅本迁移建立的两个触发器及同名函数。撤销会失去回退防护，重新启用前需等价守卫。不要反向重放流水、批量改余额、清空数据库或按超时清零。
4. 对原租约逐条查最新状态、供应商账户、请求号、账单行和版本。按 event_id 核对冻结与实扣及 outbox，再读四组对账。差异归零且有外部明细支持才恢复。有效更正使用更高版本追加差额。

## 13. G08 集成注意事项与结论

- G05 只增加具体 Ledger 方法。G02 若需要抽象，最小改动为按能力定义可选接口，保留现有 Ledger 和 HTTP 合同。RecordDelivery(ctx, lease, delivery) 只接受提交、失败、取消位和安全原因。可在 G02 定义等价值类型并由适配层转换，避免 ports 反向依赖 store。也可用同一 Outcome 重放 Finish 补记。先确认持久化再写 JSON 或 DONE，再以独立限时 context 登记结果。
- BindProviderRequest(ctx, lease, id) 用于发送后稳定标识，LookupRequest(ctx, authenticatedRequest) 返回同域原 ID 或错误。无命中仍靠 Reserve 仲裁。FinishAfterSend(ctx, outcome) 仅交给唯一授权执行者，调用方须持有独立的未执行、免费证据。观察者只用 ReleaseExpiredReservation(ctx, lease)。这些方法不替代上游所有权控制。账单只进 ApplyBill，ProviderRef 必须对应实际计费账户。
- M1 单尝试。前置未满足、提交不明、授权不明时均不得发包。未知费用保留 PENDING，取消与交付失败都不构成免单依据。项目计划仍显示 G08 等待 G03、G04、G05、G06、G07 的负责人验收。
- **G05 的 P0、P1 是否已解决？** 是，专项三项 P0、三项 P1 和联合评审涉及 G05 的 P1 存储路径均已复现并通过回归。
- **是否仍有资金一致性风险？** 有。实库样本没有未解释差异。最终用量来源、外部凭证准确性、历史无版本记录和崩溃恢复仍需跨模块核验。
- **能否进入联合回归？** G05 可以，状态为 READY_FOR_REGRESSION。联合回归需要继续核验 G02/G06 的终值、取消和交付约定。本结论不解锁 G08。
