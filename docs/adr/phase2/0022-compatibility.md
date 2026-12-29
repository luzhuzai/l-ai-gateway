# G22 兼容性提案 · 第 2 版

**按 R22 意见修订，待独立复核和负责人确认。** 基线 `a9c9b5864088f406a2f89992e2f5cf116c846282`。本文固定候选接口及拒绝行为，所有新增路径、类型、表、阈值和开关均属本次提案。本轮仅有隔离试验，尚无可部署迁移或二期服务。复核对象与复跑方式见 [G22 报告](../../../reports/G22.md)。

依据是一期开工版本的 [HTTP](../../../contracts/openapi.yaml)、[账本](../../../contracts/ledger.sql)、[001](../../../migrations/001_ledger.sql)、[002](../../../migrations/002_ledger_guards.sql)、[运行权限](../../../migrations/runtime.sql)、[G21 §四、五](../../../reports/G21.md)，以及[二期方案](../../phase2/project-plan.md) §03–08、11–12、[草案](../../phase2/contracts/README.md)和[数据字典](../../phase2/contracts/entities.md)。实际表以 001、002 为准。`contracts/ledger.sql` 缺少价目快照、账单修订及触发器，不能当作新库安装脚本。

## 一、需要确认的变更与影响

| 现状或冲突 | 提议及保持条件 | 使用者与可证伪的检查 |
|---|---|---|
| 一期 5 路径 5 操作。草案 13 路径 15 操作，无字面冲突，存在同名 Error、Id 和安全方案 | 分文件、分包生成。根 OpenAPI 和旧 SDK 保持不变，增量只占新路由。旧响应头与原操作指针分开 | G23–35。V63 旧客户端可查、同键冲突不重发，原 SSE 终点不变 |
| 一期模型严格解析，入口忽略未知头，业务 Handler 不再持有原头和正文 | 报价确认保存在服务端，按主体和操作绑定。不能靠新增未识别头限制旧入口。回调走独立原文入口 | G28、30、31、34–36。额外字段被拒，绕开商业准入的路径必须关闭 |
| 静态 Grant 和内存撤销随进程。SDK 检查点绑定凭据和 origin | 凭据换前缀保留三元主体、去重域和 family 限额。撤销版本独立于策略版本 | G23–25、30、32。撤权消息丢失、旧配置恢复、双前缀同键、旧检查点换证均需负例 |
| request 下 attempt 无三元列。outbox 对请求和尝试只分别引用主键 | 新事实用两条复合外键。既有事件先查错配，保留合法空 attempt | G29、30、36–40。V62 既要能写合法关系，也要拒绝合法 ID 的错误组合 |
| 既有 USD 成本按 attempt 入账，任务预算也是 USD。零售按 request 计 CNY | 增加明确的计费来源，历史请求不能建客户持有。控制台另设客户视图，禁止展示采购成本 | G28–31、40、41。V61 保持 ID、费用、未决与原去重摘要，双账同事务 |
| 旧引擎 Claim 返回获权者的完成函数，旧 Ledger 自管事务，worker 有独立写路径 | 在原事务中插入受限本地参与者。结算、补证、尝试间空档都覆盖。新事件独立队列 | G29、30。失败回滚全部副作用，丢提交确认只查证，额外 Delivery 不记第二笔 |
| 控制台、运营、回调、数据面信任源不同 | 显式注册、各自监听和中间件，缺少依赖默认关闭。保持 H2/H3 共用原执行入口 | G23–31、36、41。重名路由、跨域凭据、无审批与伪造来源均拒绝 |

### 一期保持不变的行为

- `POST /v1/chat/completions` 仅含 model、messages、max_completion_tokens 和可选 stream。省略 stream 等价 false，true 参与正文摘要。任务头 X-Task-Id 与 X-Step-Id 同有同无。沿用 [解析器](../../../internal/access/common/parse.go)、[签名入口](../../../internal/access/common/handler.go) 和 [identity](../../../internal/identity/identity.go) 的规范顺序、消息数组次序、UUID 规范化、原摘要密钥与域。不得把 CLI、MCP、WS、审批号、Key ID 或帧序列放进 Chat 正文。
- 身份只来自认证。先鉴权，按 `(tenant_id,project_id,principal_id,api_operation,key_hmac)` 查已登记操作，再处理新报价。三个 POST 保留 1–128 个 `[A-Za-z0-9._~-]` 字符的业务键。摘要绑定路径、task、step、规范正文。去重密钥轮换须覆盖旧版本并在同一稳定域仲裁，未具备兼查能力时禁止轮换。注册冲突回滚后只读主库胜者。
- 同体 Chat 和建任务分别返回 409 request_exists、task_exists，error.request_id 指原操作，后者还含 error.task_id。X-Request-Id 是当前响应关联号。异体 idempotency_conflict、换键复用同一步 step_conflict、task_closed 均不按原请求恢复。取消同体重放返回 200 或 202。保留 GET /gw/v1/tasks/{task_id} 与 GET /gw/v1/requests/{request_id} 的三元过滤和不可见 404。旧 Error 仅强制 type、code、message。429 保留 Retry-After 语义，禁自动重发 POST。
- 原 task.budget_nanos、attempts[].reserved_nanos / charged_nanos 保持 USD int64 数值，reserved 表示原预占，charged 仅在 SETTLED 下可有，零与未确认分开。流在首次写之前 committed，单写者，提交后不得切换、拼接或补成功帧。丢响应先按已知 ID 查证，无 ID 时仅在意图有效、原键同体且去重可靠时由调用者显式恢复。
- [G14 的 mac 与 Restore](../../../sdk/go/operation.go) 使用当时凭据和服务地址。相同三元主体携带**相同线上业务键**可以跨前缀重放。旧检查点换凭据或地址无法直接恢复，禁重新 Prepare 猜测同一次操作。已知 ID 重新鉴权后查询，否则保留原记录并人工核验。G32 如需可移植检查点，另审受保护存储、迁移与去重期。

## 二、控制面和数据面约定

### 域、请求与错误

| 域 | 准入和调用形态 | 默认拒绝 |
|---|---|---|
| /console/v1 | 独立 BFF 域，__Host-lai-console，Secure、HttpOnly、SameSite=Lax、Path=/，无 Domain。当前组织由会话及成员关系确定 | 禁用 Gateway Key、Ops 会话。所有已登录写校验精确 Origin、X-CSRF-Token、Idempotency-Key，更新还需 If-Match。切换组织更换上下文版本 |
| /ops/v1 | 独立监听、身份源与 __Host-lai-ops，同等写保护。敏感写需提级和异人审批 | 客户会话无效。审批绑定操作、目标版本、内容摘要、有效期，禁止自批、旧版和复用 |
| /public/v1 | 仅 GET 已发布的投影，忽略认证上下文，不在此域代理私有资源 | 默认 404。公开字段不得联表透传，撤销后强制重新检验 |
| /v1、/gw/v1 | 已认证网关主体、交集授权、逐请求配额。新增 GET /v1/models 与 POST /gw/v1/quotes 独立准入 | 无有效凭据 401、无动作权 403、对象不可见 404。旧入口不接受浏览器登录态代调用 |
| /callbacks/v1/payments/{channel}/{merchant_ref} | 原文限定读取与渠道验签，路径只选择受控配置 | 不能经通用 JSON 或 Chat 中间件，未持久化不确认成功 |
| /mcp、/gw/v1/ws | 独立协议认证，映射到同一有效主体、逻辑操作和执行引擎 | RPC id、session、client_request_id 均不能代替业务键或计费授权 |

G26 调用约定如下。控制台 `credentials: same-origin`，敏感响应与浏览器历史一律 no-store。受保护读返回 X-Request-Id 和需并发保护资源的强 ETag。会话引导返回 user_id、display_name、memberships、active_tenant_id（可空）、context_version 及短期 CSRF 值，未选组织仅开放本人操作。后续租户请求带 X-Context-Version，服务端与当前会话比较，旧版本 409 context_changed。切换组织或项目立即取消旧请求、清空凭证与缓存，按会话代次和资源范围丢弃迟到响应。写操作单例键按 (租户或账户域、有效主体、操作、资源、键摘要) 唯一，记录摘要及结果引用。重复写先复查权限，同体返回可安全重放的引用，异体 409。秘密只能首个成功响应返回。

新域错误是单个 `error` 对象，必填 `type,code,message,request_id`，这里 request_id 是本次 X-Request-Id。仅在有权读取的重放场景可附 operation_id、key_id，验证失败可附字段名及固定错误码，禁止回显值。type 取 validation、auth、conflict、limit、service，message 只给安全提示，前端按 code 分支。400 invalid_request、401 session_expired、403 forbidden / step_up_required、404 not_found、409 context_changed / owner_transfer_required / idempotency_conflict / key_exists / quote_changed、412 version_mismatch、422 unsupported_capability、429 rate_limited / budget_exceeded、503 authorization_unavailable / unavailable。对 401、提级、412 或报价变化保留非敏感编辑意图，重新拉取后由用户确认，禁止静默重放。登录跳转和渠道确认按其专用协议返回。

### G23–31 提议端口与注册责任

下表为签名草案。ctx 是带截止和取消的 context.Context。Scope 含 tenant_id、project_id、principal_id、actor_id、auth_revision 和 context_version，均由服务端构造。用户级操作可无租户，组织级可无项目，数据面必须有完整三元身份。所有 Tx 仅在调用期间有效。缺实现、超时和未知版本均拒绝敏感操作。

| 卡与独立注册点 | 提供者、消费方和接线 | 完成条件 |
|---|---|---|
| G23 Identity | internal/console/profile 提供 RegisterIdentity，internal/iam/identity 与 session 管认证，消费 G24 的 OwnerGuard | OIDC issuer + subject 唯一，state、nonce、PKCE 一次。登录轮换会话，注销先过交接检查 |
| G24 Projects | internal/console/projects 提供 RegisterProjects，internal/iam/tenant 提供 OwnerGuard，policy 提供 Authorize(ctx,scope,action,resource) | 接入 G23 注册激活事件，按 user_id 幂等开个人租户及项目。未接前只允许受限个人资料，禁假定有租户权限 |
| G25 Keys | internal/console/keys 提供 RegisterKeys，internal/auth/projectkey 实现 CredentialDirectory | 仅授权项目服务主体签发，前缀和 verifier 版本保留。吊销、过期、额度和来源限制按交集检查 |
| G26 Portal | web/console/src/shell 提供 account 路由与静态模块槽，web/portal 提供 showcase 页和 catalog 槽 | 独占 workspace、锁文件和主入口，使用 Identity 与 Projects 契约。缺后端功能明确不可用 |
| G27 Workspace | web/console/src/projects 导出项目路由工厂，组合 members、keys，G26 已定义的槽按明确白名单加载 | 只消费 G24、25，预览和发布由 Owner 执行。无权、归档和切换时移除旧状态 |
| G28 Catalog | internal/catalog 提供 RegisterCatalog，internal/retail/pricing 提供 Quote 和 LockPrice。web/portal/src/catalog 与 web/console/src/estimate 分槽 | 只读模型和试算，G29、30 复核价格。发布需异人审批 |
| G29 Retail | internal/retail/ledger 提供 NewRetailParticipant，entitlement 提供批次策略，archive 提供只读投影 | 仅由 G30 传入同一 Tx，账务组件无上游能力，无独立发送或提交权 |
| G30 Billing | 独占 internal/app/phase2/billing.go 与 internal/retail/bridge，接入 engine、store、recovery | 保留原 Claim、Delivery 和尝试切换。商业开关缺任一依赖时阻断收费准入 |
| G31 Playground | internal/console/playground 提供 RegisterPlayground，web/developers 独立文档及调试入口 | 消费目录、报价和单次确认，只用回环，临时凭证不落地。不开通生产授权 |

G22 获准后在 internal/app/phase2 定义独立具名槽与 RouteSpec(method,path,domain,permission,handler)，由 cmd/console、cmd/ops 各选所属域。禁止隐式 init 注册、跨域通配、重复 method/path、同形参数和覆盖原五条路径。缺槽时不挂载，声明启用但缺鉴权、依赖或版本时启动失败。G22 不导入尚不存在的包。各卡仅在自己的目录导出工厂。S00 在该卡复核后按单独授权串行增加组合根 import 和绑定，既有已冻结文件不得由业务分支抢改。G30 在自己登记的 billing.go 接线。前端由 G26 统一静态白名单，G27、28、31 仅交付各自模块。

### 身份、公开项目与撤销

- **G23**。提议 GET/PATCH /console/v1/me，GET /me/sessions、POST /me/sessions/revoke-all、POST /me/deactivation、POST /session/switch（后续相对路径均在 /console/v1 下）。PATCH 只收 display_name，成功 204。敏感变更独立提级。登录发起和 OIDC 回调专用，回调仅消费绑定浏览器、精确 redirect_uri 和有效期的 state，不沿用普通控制写的幂等头。
- **最后 Owner**。OwnerGuard.LastOwnedTenants(ctx,tx,userID) → 有序 tenant_id 列表或 error。G23 持用户锁，G24 实现在同一主库事务中按序锁该用户相关组织，锁后再读有效、未过期、未停用的 Owner。列表非空返回 409 owner_transfer_required，只在仍可见的组织内引导交接。空列表才允许在原事务标停用、撤销会话并写审计。无服务或查询失败返回 503。禁止先查后另开事务注销。成员增删、Owner 转让、注销均遵守第四节锁序。转让必须先确保新 Owner 生效再撤旧者。G23 用可控替身验证，G24 以双会话争用复测 V66、V68。
- **G24**。POST /tenants/{tenant_id}/projects 创建，GET /projects/{project_id} 读，成员变更需对应组织或项目 grant。组织 Owner 对项目公开有最终授权，ProjectAdmin 可编辑草稿，不能直接发布。GET /projects/{project_id}/showcase/preview 只返回候选公开投影和 ETag。PUT /projects/{project_id}/showcase 更新草稿并生成新版本。POST 同资源 /publish 或 /withdraw，带 If-Match、上下文、CSRF、幂等键，发布只接收已预览版本和摘要。默认私有。发布固定不可变版本，撤回与归档在同一事务删除可见指针、提高版本并发失效事件，旧审批不可恢复可见性。
- **公开白名单**。GET /public/v1/showcase/{slug} 只允许 slug、title、summary、logo_asset、docs_slug、model_aliases。slug 全局唯一，保留撤回占位避免旧链接接管。纯文本和批准的公共资源别名，禁止任意 URL、内嵌 HTML、用户传入额外字段。禁止投影内部 ID、成员、Key、权限、费用、用量和审计。首版公开响应 no-store，每次按当前发布指针读取，撤回后立即 404，失效事件驱逐已有缓存，旧版本迟到不得复活。
- **G25**。GET/POST /projects/{project_id}/keys，POST /projects/{project_id}/keys/{key_id}/rotate 或 /revoke。首次创建 201 仅一次 secret，重放 409 key_exists 仅带可见 key_id。轮换沿用 principal 和 family，重叠前缀共享原周期限额。limit_nanos 指 CNY 纳元十进制字符串，另需 limit_period、currency、timezone，首版月周期按合同明确时区，旧 USD 限额不自动换算。禁止扩大 scope、模型、IP、环境、有效期和原 RequireTask 限制。
- **撤权水位**。CredentialDirectory.Lookup 返回 GrantSnapshot，含 Scope、GrantRef、checked_at、expires_at、授权交集和 verifier_version。CheckCurrent 用于事务外复查，Claim 必须另经同事务 LockCurrent。主库在同一事务写 revoked_at、推进授权版本、写失效事件，204 仅表示提交已确认。提议节点收到事件立即失效，最迟 **5 秒** 停用旧快照，每秒主动对齐。年龄从上次成功拉取开始，以单调时钟保守计算，到界即拒绝。版本倒退、缺口、重启和主库失联禁止凭旧缓存发放新许可。排队后、每次新消息、敏感写和 Claim 前按权威水位复查，Claim 事务与撤销在同一授权行串行，Acquire 后临发再查。已获准的在途请求尽力取消，保留结算。G25 用受控时钟验证 4.999 秒、5 秒、丢失事件和节点重启，记录提交至拒绝的实际延迟。

### 撤权和 Claim 的事务边界（R22 修订）

适用于通过项目 Key 进入的商业请求，含轮换重叠期。以下为候选签名。G22 只提案，G25 提供授权校验，G30 持有事务并控制发送。其他凭据种类在具备等价的可撤销绑定并经复核前，不得借用项目 Key 或以空引用进入这条商业路径。

```go
type GrantRef struct {
    KeyID        KeyID
    FamilyID     FamilyID
    AuthRevision int64
}
type CredentialDirectory interface {
    Lookup(context.Context, Credential, Source) (GrantSnapshot, error)
    CheckCurrent(context.Context, Scope, GrantRef) error
    LockCurrent(context.Context, Tx, Scope, GrantRef) (GrantDeadline, error)
}
```

1. **认证与传递**。G25 在校验成功后把主库的 key_id、family_id、正数 auth_revision 连同 Scope 交给入口。三项按值构成 GrantRef，Scope.auth_revision 必须与之相等。S00 接线时在丢弃请求头前把这对值绑定到本次调用，禁止从请求字段、幂等键或随后查到的最新前缀恢复。G30 通过每请求的适配器把它们同时传给 Reserve 和 Claim，不写共享可变字段。对原引擎保留 `Claim(ctx, lease)`，商业适配器内部调用 `claimAuthorized(ctx, lease, scope, ref)`，成功才返回原获权者的 Finish 函数。商业请求缺绑定或接线时拒绝，禁止回落到无守卫的 BeginSend。
2. **首次准入**。原事务完成第 1、2 组后，G30 调用 G25 的 LockCurrent，再进入第 4、5 组。把原三元主体、request_id 与 GrantRef 写成 request 唯一、不可替换的准入记录，同事务交给 G29。该记录复合引用原请求及凭据的稳定归属 (tenant,project,principal,key,family)。授权版本作历史快照保留，不能外键跟随当前版本级联更新。认证前缀和版本均不加入业务键。已登记请求先鉴权查重，轮换后的有效凭据可依原权限查证，不能替换原记录、继承发送权或再建持有。
3. **同事务复验**。G30 仅开启一次原 PG READ COMMITTED 事务。按 lockLease 先锁可选 task、request、attempt，复核原租约及三元身份。按 request 读不可变准入记录，逐项比较 Scope 和 GrantRef。G25 的 LockCurrent 必须用传入的 Tx 在主库执行，锁第 3 组所需行，最终按原 key_id 锁定对应授权行 `FOR UPDATE`。锁后重读并复核组织、项目、主体、family、Key 归属、有效状态、撤销标记、版本精确相等、权限交集与适用限制，返回各有效期限的最早值。查无行、缺版本、版本升降、缺原记录或锁超时均失败。不得另开连接、缓存代查、远程调用或自行提交。
4. **一次获权**。G30 随后按第 5 组锁并验证原 request 的有效客户持有及限额。所有等待结束后再以 `clock_timestamp()` 检查授权截止、任务及请求截止和可发送的原价目条件，严格小于截止才允许原 attempt 在 HELD 下由 RESERVED 变为 SENDING，恰好更新一行。锁保持到提交或回滚。任一步失败均不授予发送许可，提交不明只查证。后续尝试各自重走上述流程，沿用原准入引用和客户持有。只有确认成功的那次提交可产生一次许可。
5. **撤权方**。G25 的撤销事务遵循第 3 组顺序，按同一 key_id 锁同一授权行，写 revoked_at、递增 auth_revision 并写失效事件。成员、项目、服务账号或 family 收权也须在同事务推进受影响的权威版本，按稳定 ID 顺序锁定，禁止只发消息。撤销路径不在持有第 3 组锁时反取请求锁。撤销先提交，等待中的 Claim 必须按新行拒绝。Claim 先持锁，撤销只能等其结束。提交后与 Acquire 等待后、临发前再以 CheckCurrent 在主库复验原引用，失败则不发送，按已有证据收尾。无法把网络发送与 PG 提交原子化，已经在途的请求尽力取消，未知费用继续待核。

[双连接试验](../../../test/phase2/g22/claim_test.go)使用一期真实请求和尝试，授权行及准入行只存在于测试 schema。撤权先行时用 pg_blocking_pids 确认 Claim 已阻塞，撤权提交后断言零行。Claim 先行时以 NOWAIT 捕获 55P03，提交前另一连接仍读到 RESERVED，随后撤销成功且不能第二次 Claim。该试验仅验证锁与绑定，不产生实际引擎许可。G25、G30 接线后须另验授权传播、实际发送计数、许可丢失、队列等待和双账收尾。

### 价目、工具与异步边界

- **G28**。Quote(ctx,scope,input) 返回 quote_id、model、contract_version、price_version、meter_version、currency=CNY、estimated_max_nanos、expires_at、assumptions。模型、合同、计量、地区、税、优惠和舍入均版本化。试算只接受 Token 假设，禁出站、禁持有、禁直接定价。生效区间左闭右开，同合同、计价维度不得重叠。发布先锁价目控制行，复查重叠、审批人、摘要和预期版本，再切活跃版本。回滚发布新版本，禁止覆盖历史。
- **真实上界**。G31 提议 POST /projects/{project_id}/playground/confirm，经用户明确确认产生短期一次授权。绑定 Scope、操作键摘要、规范正文摘要、task/step、模型、版本、CNY 上限和到期时间。只在服务端保存摘要和引用。G30 在事务内调用 LockPrice(ctx,tx,scope,intent,approval) → PriceSnapshot，复核活跃价目和服务端证明的上界。过期、版本变化、超上限均令本次新准入整笔回滚，按下方调用域映射拒绝。身份不符先拒绝。已获批的有限自动授权也要绑定相同限制。首次预占固定版本，重放查原值，切换不能提高。精确整数先乘后按版本舍入，再检验 int64 范围。客户纳元和订单最小单位均用十进制整数字符串，拒绝符号、非规范前导零、未知计量和溢出。合成 1000 入、上限 500 出的 20/60 元每百万样例，上界 50000000、实际 200 出为 32000000、释放 18000000 纳元。
- **WS / MCP**。候选版本 ws.v1 与工作包指定的 MCP 2026-07-28，旧握手另适配。WS 浏览器票有效 30 秒，绑定会话、项目、用途、Origin，5 秒内单次原子消费，禁止 URL 传票。每个 create 复验授权并抽取业务键。accepted 仅表示登记，seq=0 后严格递增，禁止再切换。usage 为累计快照。单请求仅一个 done 或 error，未知费用 PENDING，取消有独立操作键。单写者、分流限额、超限终止慢流，不连带健康流。MCP 远程验证 issuer、audience、resource、scope、期限及版本和方法镜像头，stdio 用本地授权。仅 models_list、quote、request_get、generate。generate 剥离业务键，经服务端审批再走统一 Chat。拒绝工具自报授权或路由。草案两个样例的 stream 值不同，不能互作同体重放。
- **事件和审计**。二期专用 outbox，信封必含 event_id、event_type、schema_version=1、occurred_at、aggregate_type、aggregate_id、revision、scope、trace_id、payload。业务资源带 tenant_id，项目资源加 project_id，调用再加 principal_id、request_id，尝试事实必须带匹配的 attempt_id。全局身份和未归属收件独立类型，禁止伪填租户。去重按业务域、类型、聚合键、修订，消费者按 (consumer,event_id) 唯一。未知主版本隔离，重复同值只确认，同版异值审计，乱序不倒退。audit 另记 actor、effective_principal、action、resource、decision、reason、before/after_digest、approver、time，追加写。禁止正文、Cookie、原始键、工具实参和支付秘密进入事件、日志和错误。
- **收款**。订单只收 sku、offer_version，金额由服务端固定。回调按路径选择已批准配置，限时限长读取待签原始字节及必要原始头。渠道适配器 Verify(ctx,merchant,headers,raw) 返回已认证事实，验证前禁止通用重编码。查商户、应用、交易、订单、金额、币种及终态，矛盾事实隔离。验签后 inbox 持久化才按渠道协议确认，不暴露通用代签服务。通知和主动查单归一后去重，同单第二笔真实成功记暂收，禁止重复发放。G36–39 再以渠道向量独立验证。

### 报价变更与原错误形态（R22 修订）

| 调用位置 | 约定与恢复 |
|---|---|
| 新控制面确认及明确支持该码的新增接口 | 返回 409 quote_changed，request_id 关联本次响应。重新试算并明确确认后才能签发新授权。普通试算本身不锁价 |
| 原 POST /v1/chat/completions，提交前发现报价授权失效 | 原事务先回滚，G30 在商业适配器将这一种拒绝映射到已有 domain.Forbidden，由原 Handler 返回 403 forbidden，type 为 gateway_error。旧响应仅携本次关联号，无原操作指针。禁止向该路由透传 quote_changed。不得将数据库故障、未知提交、预算拒绝或已登记请求误映射成报价失效 |
| 已登记操作和普通冲突 | 先复验可见性与去重，原 request_exists 保留原操作 ID。idempotency_conflict 只用当前响应号，禁止带其他请求的指针。不可见查询和跨主体任务追加返回 404 not_found，仅含 error 的 type、code、固定 message 与当前 request_id，禁止附带请求、任务和尝试详情 |

[G14 解码器](../../../sdk/go/response.go)把未知 409 归为 unexpected_response，显式恢复时继续保留 ErrUnknownID。403 对应确定的拒绝。首次 Do 遇 403 时 SDK 会将本次响应号同时记入 RequestID，不能将其当作登记成功的证据。显式 Recover 遇 403 时 RequestID 为空，禁止自动重发，不能凭拒绝推断此前未知操作未执行。旧客户端只知道授权不足，报价细节须在有权的新确认入口获取。合成错误向量与原 H2 Handler 的 404 实测分开报告。

## 三、PG16 增量设计

在经核实的 owner schema 上追加版本。保留一期六表、触发器、工作队列、旧列类型和约束。共用三元身份 UUID。时间用 timestamptz，金额比较和累加显式扩大精度，最终存 bigint。以下为关系与拒绝规则，正式 SQL、角色脚本和回退演练须在确认后交付。

| 关系组 | 主键、引用和写入约束 |
|---|---|
| users、identities、sessions、challenges、tenant_memberships、invitations | issuer + subject 唯一。单次挑战和邀请存摘要，限用途、受众和期限。成员唯一 (tenant,user)。会话锁定主体、安全和组织上下文版本，撤销不可逆 |
| tenants、projects、public_revisions、role_bindings、service_accounts、credentials、families、ws_tickets | projects 唯一 (tenant,project) 和 (tenant,slug)，子表用同组外键。授权组合 NULLS NOT DISTINCT，组织授权与项目授权分别约束，项目级禁空。主体唯一 (tenant,project,principal)。Key 和 family 引用该组合，前缀全局不复用，票据摘要唯一且条件消费影响一行 |
| control_operations、approvals、audit_events、outbox_v1、consumer_receipts | 主体域分开，业务去重键见第二节。审批绑定目标版本及内容摘要，actor 与 approver 不同。独立事件队列，旧 worker 无新队列权限 |
| offers、retail_prices、price_heads、quotes、authorizations、route_snapshots、decision_logs | 商品及价目发布后不可变，报价只引用合同和价目，授权另表一次使用。决策快照按策略版本、证据水位和审批摘要追溯 |
| request_admissions | 按 request_id 唯一，复合绑定三元主体、请求及稳定凭据归属，固定 GrantRef。仅允许同一准入事务新增，禁止替换引用或随轮换更新 |
| request_origins、usage_facts、retail_holds | 原 gateway_requests 加唯一索引 **(tenant_id,project_id,principal_id,request_id)**，attempts 加唯一索引 **(request_id,attempt_id)**。新事实两条复合 FK 同时成立，必填列 NOT NULL。usage 按 attempt、meter、source、revision 去重。来源行 request 唯一且不可改。hold 主键 request_id，携同一三元组及常量 retail，复合引用 origin，禁止关联 legacy_internal |
| retail_accounts、quota_windows、entitlement_lots、allocations、journal_entries、journal_lines | 账户与周期不复用。来源、订单行和 benefit_line 唯一发放。分摊按同租户的 request + lot 唯一。使用、调用冻结、退款冻结、已退及争议占用按互斥份额合计不超过发放。凭证按 tenant、kind、business_ref、revision、currency 唯一，初结另设每 request 一次。行按 tenant、entry、line_no 唯一，复合引用同租户同币种凭证和账户，提交时同币种有正反分录且和为零，差额只追加 |
| orders、order_lines、payment_attempts、callback_inbox、captured_payments | 父子按 tenant + order 等复合 FK。外部单号、事件号、交易号分别按隔离环境、渠道、商户域唯一，缺事件号仅保留摘要辅助，依赖交易去重。每单最多一个主履约收款，真实重复收款另存。未知归属收件独立隔离，绝不直接入客户账 |
| refunds、disputes、settlements、reconciliation_issues、invoices、invoice_allocations | 原收款复合引用，退款号和案件修订分离，清算按商户及批次行去重。锁可开票来源，申请中与已开总额受限，红冲指向原票。未决退款保持原份额和编号 |

**权限分离**。迁移 owner 独占 DDL，运行角色不继承 owner、SUPERUSER、BYPASSRLS 或 schema CREATE。原 gateway 沿用 runtime.sql，管理实例另保留 internal/store/task/store.go 中 CheckPermissions 所需列级授权，worker 不得新增请求或尝试。新增身份域管理会话和成员，密钥域仅凭据目录读校验器，控制台只读脱敏视图，公开域仅投影，运营审批与申请分权。商业执行角色仅通过受限写入函数记账，拒绝直接改历史余额、分录和事件头。回调只写收件，履约专用角色归一并记账。租户表按复合 FK、授权过滤和事务内 SET LOCAL 范围约束，跨租户测试覆盖池复用。对需要策略的表启用 FORCE RLS，缺上下文拒绝。特权函数固定 pg_catalog、受信 schema、pg_temp 的顺序，禁 PUBLIC EXECUTE。旧交易没有二期上下文，不得给旧表加会破坏其读写的策略。

### 升级、回填与读视图

1. 记录源提交、目标 schema、owner、角色、已装版本及校验和。在单写者维护窗口做预检。空库只装一次 001 → 002，已有库核验列、类型、触发器、索引有效性和权限，缺失或漂移停止。恢复队列按部署单独核对。校验去重键、孤儿、错租户、错误 task/step、attempt 与 request 不一致，包括**没有 posting 的 outbox**。治理事件可无 attempt。先跑一期四组对账，非空停止并保留差异。
2. 迁移记录以版本唯一，持同库迁移锁，逐版在有 lock_timeout 和 statement_timeout 的事务执行。校验和不一致拒绝。已完成同版再验实际对象定义与索引状态后跳过。先建两条唯一索引再建新表和 FK，按依赖补数据、验证约束、建只读视图，最后授最小权限。索引构建超时整版回滚，另审维护窗口。不能仅凭 IF NOT EXISTS 判定成功。
3. 导入既有授权时保留 UUID、prefix、完整凭据的 SHA-256 verifier、verifier_version、到期时间、模型与输出上限、RequireTask、ReadRequests、ManageTasks。以原约束与新策略交集生效。未知主体归属、缺失撤销水位、冲突或无法确认有效性时隔离，禁止按历史请求重建可用 Key。启用前比较静态与新目录有效授权，旧版本不能覆盖吊销墓碑。
4. 停新收费，在记录的源快照内分批标记存量为 legacy_internal，按稳定主键记批次与计数。固定每批源 ID、归属与摘要，重跑使用同一批清单，禁止重新扫描全库把切换后的合法 retail 当存量。按 request 去重插入后必须在同一事务对完整清单逐行比对三元归属和来源，缺行或异值整批回滚，单独记录差异并阻止收费开关开启。严禁仅靠 ON CONFLICT DO NOTHING 判定成功。来源表拒绝 UPDATE、DELETE，运行角色无直接写入或 TRUNCATE 权限，受限函数只在创建新请求时允许登记 retail。切换前通过写入屏障补齐增量并复查差集。历史未确认费用照旧核账，**不回填客户持有、客户分录或权益消耗**。新付费请求在创建事务明确写 retail，来源缺失时拒绝收费准入，不能按时间、当前开关或 USD 金额推导身份。旧应用仅可服务已隔离的非商业范围，其新记录需下次切换前再次核验。
5. 旧应用继续使用原表。候选 v1_request_cost 只为受限核账保留原 ID、状态、USD 预占、已确认成本与策略版本。customer_usage 只显示获权主体的零售价目、CNY 持有、实收和待核，不联出采购价。旧 Key 的原查询能力须按原授权保留。新增零售身份不能借该视图或旧 GET 读取内部成本，按权限单独开放客户投影。核验各批次行数、全量标识、摘要、旧价目、逐账户 held/spent、分录、未决年龄和去重引用。重跑期间禁止覆盖已有商业来源。

## 四、事务参与者和锁顺序

[原 transaction](../../../internal/store/store.go) 是唯一事务所有者。G22 只拟定义新端口，保留 ports.Ledger。G29 提供本地实现，G30 在原事务闭包内注入。建议签名如下，正式 Go 类型另待批准。

```go
type Tx interface {
    Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
    Query(context.Context, string, ...any) (pgx.Rows, error)
    QueryRow(context.Context, string, ...any) pgx.Row
}
type OwnerGuard interface {
    LastOwnedTenants(context.Context, Tx, UserID) ([]TenantID, error)
}
type RetailParticipant interface {
    Reserve(context.Context, Tx, Admission) (HoldRef, error)
    Finish(context.Context, Tx, Settlement) error
    Correct(context.Context, Tx, Adjustment) error
}
```

Tx 由受限包装器借出，禁止持有原连接、事务控制 SQL、另开池、提交、跨调用保存和外部调用。仅给受信同进程模块，接口本身不构成 SQL 沙箱。Admission 必含 Scope、GrantRef、request_id、attempt_id、attempt_no、业务摘要、批准引用、价格快照、账户周期、来源、上界和有效截止。HoldRef 指向原 request 与版本。Settlement 明确 request、attempt、证据引用、计量修订、执行状态、交付状态、是否终结整个请求，以及独立客户费用决策。Adjustment 需原凭证、依据、修订和审批。每次写按身份和原版本重查。同版同值幂等，同版异值隔离。

### 统一锁图

左到右获取。各操作取有序子集，同类多行按稳定主键升序，禁止锁后再倒取。外键隐式锁、唯一键和触发器也计入。先在锁外解析和验证外部证明，锁内重读权威前提。旧任务创建的主体配额 advisory lock 保留为独立最前步骤，其他路径不得在持锁后请求它。

| 次序 | 资源 | 使用约束 |
|---|---|---|
| 1 | 可选 task → request 或去重唯一键 → attempt | 严格沿用 lockTask、lookup、lockLease。原治理任务与请求无 attempt 时跳过。一个事务只推进一个逻辑请求 |
| 2 | 原 post_attempt 写旧 outbox → USD tenant → project → 可选 task 账户及 postings | 保持 001 触发器真实次序，禁止先锁零售再改 attempt。更新已锁行的计数时不再获取新对象锁 |
| 3 | 受影响用户 → 组织 → 项目 → 成员 / 角色 → 主体 → family → credential → 按 key_id 的授权水位 | Owner 变更先锁所有涉及用户，再锁涉及组织并重读。注销遇新增组织或集合漂移中止重算。授权变化只更新权限和失效事件，取消在另一个短事务做 |
| 4 | 控制操作唯一键 → 价目控制行 → 单次批准 → 订单 → 支付尝试 → 收款 → 退款 / 争议 / 发票来源 | 只取需要的子集。回调收件先独立持久化，队列认领先提交。查单和回调共用同一归一事务。发起外部退款前只落请求和锁定份额 |
| 5 | 零售账户 → 周期限额（租户、项目、family、Key）→ request 持有 → lot_id 升序 → 分摊 | 消费、赠送、退款、争议与调整统一。批次先按业务策略选，按 ID 加锁，锁后重算资格与剩余，禁止按选择顺序抢锁 |
| 6 | 凭证和行 → 新事件 / 去重收据 → 审计 | 同币种平衡后同事务提交。只对队列认领使用 SKIP LOCKED。通知、补查、发送与导出在事务外执行 |

- **首次准入**。锁外确认主体和可证明上界。原 reserve 插入 attempt 后 001 已写 USD。G30 在同一事务检查商业准入、授权版本和价目，写 origin、客户持有、批次、配额与事件。任一步失败原任务计数、请求、尝试、USD 与客户侧一起回滚。保持原 5 秒事务上限，取调用剩余期限更短者。提交不明只查主库，未确认 Claim 不得发送。
- **获权与切换**。引擎 Pin 后，BeginSendWithPermit 在锁内检查有效持有与授权水位并确认 RESERVED → SENDING。仅成功提交的获权者可用一次，Acquire 后再验证。外部验证不能延长事务。切换必须有可信未执行且免费双证、未取消、未提交、无副作用、同一限价允许且尝试与期限有余量。第一次 FAILED/RELEASED 且 request 仍 RUNNING 时保留客户持有。第二次重算 USD，复用并校验原持有，不重新消费确认或建客户冻结。间隙崩溃按 request 锁核查无第二尝试且确证免费后收尾。
- **终结与补证**。在 postFinish 原事务的所有有效分支覆盖 HELD 和后续 PENDING 补证，不能漏掉旧代码提前返回。仅凭可信用量或证据按锁定客户价初结一次，差额归原批次。未知分别保留 PENDING，禁止 TTL 清零。取消请求、实际执行与结算依据分离。ApplyBill 和 NoChargeResolver 需要独立审查证据的适用范围。供应商修订只改 USD 并发出核查事件，不能自动追扣 CNY。RecordDelivery 只补投递事实。worker 只结算恢复，不能获发送权。处理中使用原快照和限时独立收尾上下文。
- **支付和售后**。取第 4–6 组有序子集。先锁订单，确认交易及主履约归属，再锁零售账户和批次。退款发起、成功和失败分事务，状态未知保留锁，使用原退款号查证。多收、同版异值、错商户和跨账不符进差错队列，不允许在回调中调用网关。

## 五、切换、回退与跨卡变更

候选开关按环境和租户控制，默认关。顺序为目录只读影子比对 → 新授权 → 控制台 → 隔离商业准入 → 模拟权益 → 支付测试及协议入口。影子禁止发送或记第二笔账。开关与审批版本持久记录，拒绝回滚授权水位。开关关闭不得将已有商业租户透传给无客户账的旧处理链。

出现错租户、第二次发送、重复初结、缺持有、期初差异、撤销超时或老版本绕行，立即关受影响的新准入及高风险履约，报警并保留证据。保留回调收件、查单、撤销、限时恢复、原价目、去重及审批。隔离未完成商业请求，按原版收尾。可以回退 UI、路由和非商业服务二进制，不执行降表或清账。按 request → attempt → provider_ref / provider_request_id → 账单行和版本，另按 request → 持有 → 批次 → 分录 → 订单及支付事实逐笔核对。复跑四组旧对账、新账同币种平衡、批次守恒、重复履约、错配事件、未决和独立回环接收数。差异为零且负责人复核后再恢复。

### 需 S00 单独安排的最小变更

| 边界 | 变更与责任 | 解锁条件 |
|---|---|---|
| internal/access/common/handler.go、headers.go，internal/app/config.go、handler.go、tasks.go | 当前 Config.Keys 固定 *auth.Store，解析后清空请求头，业务 mux 私有。另审认证后按请求传递 Scope 和 GrantRef、可替代凭据查询及复验接口、数据域路由注入和商业身份拒绝旧路径的守卫。G25、28 完成后由 S00 逐项接线，不能另起同义网关 | 静态权限逐项对比，撤权、旧 Key、H2/H3 一致性、查询和无越权测试 |
| internal/app/phase2 的各模块绑定及 cmd 组合根 | G22 只建槽，后续卡交付对应实现。S00 独占跨范围 factory 绑定、启动检查和路由冲突复验，前端入口由 G26 管理 | 每次变更登记来源卡及版本，未获授权的入口保持关闭 |
| internal/engine、internal/store、internal/recovery、internal/app/phase2/billing.go | G30 写原 reserve、Claim、postFinish、补证、ApplyBill 和间隙收尾的事务接点，负责绑定 GrantRef、向 G25 传入同一 Tx 及旧域报价拒绝映射。若需 internal/app/gaps.go、cmd/worker 或一期授权脚本，由 S00 另审 | V85–87 及 JR04、RG02、H2、回滚、断连证据，旧 worker 不越权 |
| contracts/openapi.yaml、001、002、runtime.sql、已有 ports、SDK、go.mod/sum 和 CI | 本提案不改。增量独立命名。Tx 沿用现有 pgx/v5，不提新增共享依赖。后续生成器、锁文件与任务工具变更需列版本及兼容影响 | 负责人确认本提案后只在 G22 范围实施，跨目录改动仍须单独授权 |

## 六、复核与实施验收分界

| 场景 | 本轮应能复现 | 实施复核必须追加 |
|---|---|---|
| V61 | 001、002 在隔离 PG16 建真实历史，测试用关系重复添加，旧读写、未决、已结、来源不可变及冲突停批、四组对账和整笔回滚 | 正式全套迁移与角色执行两次，空库、脏数据阻断、对象漂移、迁移中断续跑、静态授权和可选任务、旧程序回退及新商业准入隔离 |
| V62 | 单列外键错误组合对照、四种复合拒绝和真实 v1 三维错误身份 404 原始响应白名单 | 在实际新表、实际 API 和最小运行角色复测父子写、跨租户和同租户错项目、列表、角色切换和池复用，断言零泄漏、零计费、零发送 |
| V63 | G14 原 SDK、真实 v1 H2、原指针、轮换、异体冲突、报价拒绝解码向量、两种样例投影及一期回归 | 正式新增路由与旧处理器共存，双向版本矩阵，认证域隔离、Schema 正反例、回调原文、缺失依赖、开关、SSE 截断和 H2/H3 复测 |

本次没有以部署脚本或共享代码实现上述候选接口。R22 只判断提案能否进入实施。通过后负责人明确确认同版，才在原会话进入 C22。实施完成仍需独立复验，不解锁 G23。
