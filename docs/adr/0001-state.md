# ADR 0001 · 文本 Chat v1 的状态、证据与模块边界

G02 决策草案，待评审。以 [OpenAPI 0.1.0-draft](../../contracts/openapi.yaml) 和 [PostgreSQL 16 DDL](../../contracts/ledger.sql) 为准。Go 合同放在 [domain](../../internal/domain) 和 [ports](../../internal/ports)，两者均不依赖 HTTP 或数据库驱动。G03 至 G07 共用这些类型。传输 DTO 和数据库行在各自边界显式转换，禁止直接序列化 Intent 或 Outcome。

## 四组独立状态

初始状态依次为 ACTIVE、ACCEPTED、RESERVED、HELD。下表穷举允许边，**每行未列出的目标都禁止**，包括自身、未知值和回退。没有允许边的状态禁止全部迁移。重放已落库的事件只读原结果，账单修订追加冲正，不重新进入结算状态。

| 对象 | 当前状态 | 允许目标 | 关键限制 |
|---|---|---|---|
| 任务 | ACTIVE | CANCELLING、CANCELLED、EXPIRED | 无在途可直接取消。截止关闭准入 |
| 任务 | CANCELLING | CANCELLED | 等本地调用结束，禁止新尝试 |
| 任务 | CANCELLED、EXPIRED、COMPLETED | 无 | COMPLETED 为预留枚举，首版没有完成接口 |
| 请求 | ACCEPTED | RUNNING、SUCCEEDED、FAILED、CANCELLED | 治理操作可直接成功，Chat 有预占才进入 RUNNING |
| 请求 | RUNNING | SUCCEEDED、FAILED、CANCELLED、UNKNOWN | 切换期间仍是 RUNNING，不重复迁移 |
| 请求 | SUCCEEDED、FAILED、CANCELLED、UNKNOWN | 无 | 后到的费用证据单独处理 |
| 尝试 | RESERVED | SENDING、FAILED、CANCELLED | 未确认 SENDING 前禁止调用上游 |
| 尝试 | SENDING | STREAMING、SUCCEEDED、FAILED、CANCELLED、UNKNOWN | 首次流式输出标 STREAMING。非流式可直接结束 |
| 尝试 | STREAMING | SUCCEEDED、FAILED、CANCELLED、UNKNOWN | 不回到 SENDING 或 RESERVED |
| 尝试 | SUCCEEDED、FAILED、CANCELLED、UNKNOWN | 无 | 第二次尝试须另建 ID |
| 账务 | HELD | SETTLED、RELEASED、PENDING | 与尝试终结原子写入 |
| 账务 | PENDING | SETTLED、RELEASED | 必须获得新证据，时间流逝不解冻 |
| 账务 | SETTLED、RELEASED | 无 | 不重新预占 |

`Transition` 只检验一条边。`AttemptStatus.ValidPair` 复核 DDL，活动尝试当且仅当账务为 HELD。结束后由 `ClassifyBilling` 进一步限制可用组合。发包、冻结、扣费的唯一性由 G05 在短事务中比较库内状态、身份、请求、尝试、次数和金额，绝不依赖进程内检查结果。条件更新影响行数不为一或提交结果不明都不得发包。恢复只核账。

## 费用与切换

- 认证结果绑定租户、项目、主体。独立 Chat 的 TaskRef 为空，任务 Chat 必须同时有 task 和 step，治理操作仅有 task。一个 step 只绑定一个请求。同一逻辑请求锁定配置、请求摘要、身份和总截止。Snapshot 不含密钥，候选仅通过部署引用关联服务端配置。一个尝试固定一个价目版本。
- 计价使用任意精度十进制美元（BigDecimal 语义）。G05 的 pricing.CostUSD 从原始纳美元价目精确换算，分项向上取整到 9 位小数，再加固定费、取最低费下限。预占和实扣通过 pricing.Cost 检查范围后转成 int64 纳美元，保留 API、价目快照和 PG 的现有格式。文本输入与输出分项按每百万计价，含固定费和最低费，禁止重复计入推理量。G05 在锁定价目下做高精度乘法、向上取整与范围检查，无法证明上限的阶梯价或附加维度拒绝准入。累计 Usage 使用最新可信快照，不累加多次快照。
- 缺少证据时保留 PENDING 和原冻结。仅 NotExecuted 与 NoCharge 同时成立且无矛盾才 RELEASED。VerifiedUsage 必须有可信用量和已计算金额，VerifiedBill 必须有核实的账单金额，才能 SETTLED。缺失金额用 nil 表示，确证的零才用数值零。负值、矛盾证据返回错误，保留原账并交核验。查询仅 SETTLED 显示实扣。HELD 和 PENDING 都冻结，只有 HELD 占并发。
- `CanFallback` 是纯函数。只考虑仍为 RUNNING 的请求和已释放的 FAILED 尝试。需要明确未执行且免费、失败原因允许、策略与候选相容、剩余次数和预算充足、原 deadline 内仍有时间。取消、下游提交、投递失败、可能已发送或产生副作用都否决。单独 429 或 5xx 无法证明免费。G08 默认只允许一次。G12 若启用切换，旧尝试先结束，新尝试另行 Reserve 和 BeginSend，复用 request 与 step。中间崩溃不得补发。
- `EarliestDeadline` 取服务端期限与可选调用方、任务期限的最小值。Clock、NewID 由组装层注入，测试用 testclock.New、porttest.IDs。原 Lease.Deadline 是切换的上限。清理事务使用新的独立限时 context，失败交恢复。

## 事件和资源所有权

1. Router 读不可变快照。Adapter.Validate 只做本地检查。BeginSend 成功的唯一持有者才可 Open 一次。Open 失败由适配器清理并返回带发送和费用证据的 Failure。成功后由引擎持有 Stream，单读者同步调用 Next。取消可并发调用幂等 Close 解除读阻塞。所有退出路径归还流和并发槽，只关闭当前流。
2. 一个执行循环同步消费 Event 并调用 Sink.Emit。事件文本仅供本次处理，不写账本、日志或异步队列。Sink 绑定请求 context 和写期限。Start、空文本、单独 Usage 不提交。首段非空文本或合法 Finish 才允许流式提交。WriteHeader、Write、Flush 或隐式写头前先置 committed，写失败保持已提交。取消回调只通知和关闭上游。
3. 合法空回答仍须有有效 Finish 和 End。Finish 后可有 Usage。孤立 End、无法续接的提前 EOF、未知关键语义、非法顺序均中断。Fault 后不发成功终点。已提交时最多写一次错误事件，未提交时映射为 HTTP 错误。非流式完整验证后一次交付。唯一终结者先持久化结果再发送成功终点。上游先完成时，晚到的下游取消只影响交付，取消请求与费用证据分别记录。

### 同模型断流续接

- 已交付非空正文或合法 Finish 后，若上游读到 EOF 或 UnexpectedEOF 且下游仍可用，允许用同一个物理模型重新请求未读部分。G08 调用 `ports.ReadStream`，传入原 Attempt、Stream、可选 ResumeFunc 和同步消费函数。消费函数负责 G07 唯一写者和 End 前持久化。调用者交出流的关闭责任，ReadStream 在取消时也会主动 Close 解除读阻塞。
- G06 只有在上游支持按原生成标识和位置无重复续读时才提供 ResumeFunc。该函数绑定原服务端账户和部署。不能按相同逻辑别名换模型，也不能再次发起生成。事件须携带物理模型、稳定的 ProviderRequestID 和上游可核实的连续 Position，从 1 起算。不得用本地网络分块计数冒充可恢复位置。缺乏标识的普通流可正常消费，断流不续接。
- 每次尝试最多一次续读，先关闭旧流，再从最后成功消费的事件之后读取。沿用原期限、同一写者、同一状态机、同一次预占与结算。续接后的第一帧和后续所有帧都检查模型、生成标识和下一位置。错源、重复、缺口、再次断流即停止，不输出异常片段，不补成功。取消、写失败、Fault 或超期都禁止重连。
- 续读不走 CanFallback，不发放第二个 BeginSend 许可。费用不明仍按 PENDING 处理。当前未实现跨客户端重连、进程崩溃后恢复正文或另开付费生成补写。

## G08 组装约定

以下为后续卡需实现的注册点。G02 仅定义合同，不启动业务入口。

- G08 在 internal/app 持有 Dependencies，显式注入 Clock、NewID、Router、Ledger、按部署选择的 Adapter 和每请求新建的 Sink 工厂。先构建业务 mux，注册 POST /v1/chat/completions、GET /gw/v1/requests/{request_id}，调用 `registerTasks(mux *http.ServeMux, deps Dependencies) error`，再统一包裹认证、限额和取消处理。只构造一次共享 http.Handler。
- G08 在 internal/app/tasks.go 提供默认不注册路由的函数。G10 仅替换该文件的接线，添加创建、查询、取消任务三个路由。G08 在 internal/app/h3.go 提供 `newH3(handler http.Handler, deps Dependencies) (ports.Entrance, error)`，默认返回 nil、nil 表示关闭。G13 仅替换这处接线，传入与 TCP 完全相同的 Handler。两个扩展都无需修改主启动循环。
- G08 先验证依赖并绑定所有已启用入口，失败则回收已分配资源。每个入口独立运行 Serve，所有必需入口可用后再就绪。接到退出信号或必需入口异常先撤销就绪，使用独立有界 context 并行调用各入口 Shutdown，停止准入和排空。超时取消剩余执行，等所有 Serve 与清理任务返回后再关存储。未配置时保留 G01 的 503。禁用 H3 不影响 TCP。

[porttest](../../internal/ports/porttest) 只供合成测试。内存账本每实例一请求一次尝试，验证条件更新、身份和证据，不模拟 PG 余额、幂等冲突或账单修订。后续实库、真实传输和故障上游必须各自验证。
