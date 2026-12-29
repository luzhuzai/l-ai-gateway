# G22 增量安装与撤回

[修订 2](../../docs/adr/phase2/0022-compatibility.md) 规定兼容边界、身份、锁序和停用顺序。安装单元是 Go 包 `migrations/phase2` 的 `Upgrade`。编号 SQL 是同一事务内的片段，禁止独立执行。使用 PG16 主库、独占维护窗口、受信 schema 和专用 owner 连接。执行前停止新授信与收费，保存可恢复快照、源提交、部署角色、静态授权清单和恢复队列水位。每套 schema 的九个组角色都在集群内独立命名，不能与其他库重名。迁移账户需要建角色权限。

1. 空 schema 按顺序仅执行一次 [001](../001_ledger.sql) 和 [002](../002_ledger_guards.sql)。已存在的一期库不得重装。旧应用仍按 [runtime.sql](../runtime.sql) 配置权限。task 管理与 worker 仍分别按原服务检查。不要将任何运行账号设为 owner、超级用户或赋予 BYPASSRLS。
2. 用 owner 在原 schema 执行 [四组对账](../../contracts/reconcile.sql)，每组必须零行。使用小写字母开头、至多 40 个小写字母、数字或下划线的专用 schema，禁止 public 和自定义默认授权。连接不得与业务池共用。安装入口如下。

```go
import phase2 "github.com/luzhuzai/l-ai-gateway/migrations/phase2"

// ctx 有截止，conn 是处于空闲状态的 *pgx.Conn。
err := phase2.Upgrade(ctx, conn, schema, phase2.Options{})
```

3. 安装检查 PG16 目录指纹，包括原触发器、约束、函数体、列和索引。指纹对应 G21 基线的专用 schema，额外的扩展对象、拼装表或 PG 反编译格式差异都可能停机拒绝。先调查差异，禁止直接改校验值。原账写屏障、预检、DDL、组角色、回填与差集校验均在事务内。锁等待 3 秒，单语句 20 秒，整体 60 秒或调用方更短的截止。回填每千条一个逻辑批次，整版原子提交，未做大库容量验证。
4. 记录 `phase2_migrations` 的来源、目标、owner、版本、脚本与对象摘要。执行相同入口第二次，复核新增权限和授权水位，在相同来源清单上比对，检查每个批次的行数及差集。原应用回退后新增的无来源请求会触发 `capture_required`。只有在确认这些操作全部属于隔离的非商业范围并重新建立写屏障后，才允许 `Options{CaptureDelta:true}`。不得依时间或当前开关判定商业身份。来源异值、旧摘要变化、缺失来源、事务提交结果未知均先查证，禁止手工修账或直接重试业务请求。
5. 静态凭据只在已核实的组织、项目、服务主体与 family 存在时，由 owner 在独立短事务调用 `ImportStatic`。使用已确认有效的完整授权快照和正数授权版本。错误必须回滚整笔导入，隔离不明记录。不得通过历史调用推断可用凭据。切换前比对模型、任务要求、查询和管理能力、有效期、来源及撤销墓碑。目录接线、策略交集和传播实测归 G25。
6. 原网关写路径只在后续审批的 G30 事务接线后启用。业务角色只授权对应组，所有 `lai.*` 设置来自已验证的受信服务器，事务内设置，禁止让租户执行 SQL。`billing` 的 `bind_retail` 要求新请求、初次尝试、事件和 posting 来自同一顶层事务。禁止将这些插入封装到独立 savepoint。`lock_grant` 只是授权行锁，持有它不代表已经获得发送权。最后的额度、期限、报价条件、一次许可仍归 G25、G29、G30。
7. `current_features` 以环境、组织及功能读取最新修订。启用要求独立审批人在到期前批准并消费对应版本，摘要取 UTF-8 的 `tenant_uuid/environment/feature/revision/on` 的 SHA-256。关停追加更高版本，不能降低授权水位或将已收费租户退入旧结算路径。该视图不会主动开启任何业务模块。

## 角色复核与公开版本

首次安装和重复升级都会检查九个二期组的有效权限。每组必须有本 schema 的 USAGE，禁止转授或 CREATE。各组不得通过直接授权、列授权或 PUBLIC 访问一期六表、已安装的 G09 队列或执行 post_attempt。原网关、任务管理实例和 worker 的授权保持独立。发现漂移返回 ErrDrift，迁移不会代为修改授权。由 owner 对照 [权限脚本](006_access.sql) 核实实际授权来源，恢复最小权限并复核四组对账后重跑。

公开版本按 [Showcase](../../contracts/phase2/openapi.yaml#L1840) 约束标题、摘要、资源名和模型别名。标题和摘要按 Unicode 字符计数，模型别名区分大小写，允许空列表。公开读遇到不符合契约的记录会返回 503 unavailable。应撤下异常版本，重新预览和批准合规的新版本，禁止就地修改已批准的内容。

## 二期事件写入与项目续页

- 生产者先按[事件契约](../../contracts/phase2/events.schema.json)校验完整信封和载荷，在同一事务内先建立父记录，再写 outbox_v1。只读写契约字段，生成列仅供数据库外键使用。聚合类型与事件类型一一对应。项目、请求、尝试、客户预占的聚合标识必须等于对应范围标识，预占以请求为主键。用户和未归属回调引用全局父记录。成员使用本租户的 user_id，凭据使用当前项目和主体下的 key_id 及 family_id，订单引用本租户的 order_id。
- 合同发布前将租户、合同标识、合同版本、模型和价目版本写入只追加的 tenant_contract_prices。它引用已有 retail_prices，事件按租户、合同标识和载荷中的两个版本引用该记录。保留原价目和报价写入接口。九个运行组没有直接写事件或合同关联表的权限。错配须回滚，不能当作重复确认或改写已提交修订。
- [项目列表](../../contracts/phase2/openapi.yaml#L277)按项目 UUID 升序读取，每次按当前会话与权限重查。游标只标记上页最后一行，不保留数据库快照。归档、撤权立即影响下一次读取，新增授权位于边界之前时须从首屏刷新。单个 ProjectReader 的随机签名密钥仅在该实例生命周期内有效。多实例或需要跨重启续读时，用 ProjectReaderWithCursorKey 为同一部署注入同一独立的 32 字节随机密钥。密钥轮换后旧游标返回 400 invalid_request，客户端从首屏重新读取。

## 价目、订单与开票

- G28 按合同版本和模型锁定 price_heads，先验发布审批和预期版本，再写入左闭右开的价目区间。定时写入不改变活跃版本。G40 按租户和订单锁定已付订单，再写申请分摊。两处触发器都在校验前更新同一父行，保留原业务值。PG16 的行版本变化使等锁前就持有旧快照的写者发生写冲突。单独使用 FOR UPDATE 无法让可重复读事务看到对方已提交的子行。
- 发生 40001 时回滚整笔短事务，使用原业务键和新快照，在原截止时间内有界重试，重新验证审批、区间或可开额。23P01 表示区间重叠，23514 表示检查失败，禁止原样重试。提交结果不明先查原记录，不重发外部请求。价目、订单的更新时间或触发器不得把这两次同值更新解释为发布、支付或履约。分摊保持追加，G40 接入冲红时还须复核可开来源及调整依据。
- G29、G30 在首次零售预占时锁定请求、租户、项目、主体、来源、币种、合同版本、模型、价目版本及费用上限。切换尝试、PENDING 补证和结算均沿用原行。只有 state 和 settled_nanos 可更新，释放保留原行，禁止删后重建。调整以原始版本为依据另记凭证。该约束不负责判定首次准入是否获授权或是否已有结算证据。
- G36 在[创建订单](../../contracts/phase2/openapi.yaml#L568)的事务内按服务端签约主体确定环境和渠道配置。生产写入须显式指定环境，旧测试夹具省略时限定为 sandbox。在同一事务内先写订单，再写完整的订单行和 order_merchants，每个可选渠道仅绑定一条本环境的商户记录。至少核实一条有效绑定才可返回 201。即使订单仍为 OPEN，提交后也不能补写首行、追加权益行或补选商户。重放读取原快照。若同事务发起首次尝试，bind_checkout 同步固定其渠道绑定，已有绑定仍由复合外键复验。仅记录本地尝试，提交后才允许调用渠道。
- 后续尝试只能选择该订单已绑定的渠道，须复验商户仍然可用，禁止前端指定商户、换环境、替换应用或修改订单商品快照。商户配置变化使用新引用。多渠道成功收款分别保存，主履约唯一，第二笔记暂收。权益行与商户选择都以数据库写入的订单创建事务号为界，更新状态或申请开票不能重新开放写入。跨集群逻辑恢复须重新核实事务号与历史绑定，未核实前关闭支付写入。
- G36–G40 在收款归一事务中核对原订单和尝试。入账后固定租户、收款号、订单、付款尝试、渠道环境、商户、外部交易号、金额及币种，禁止删除。只允许按业务证据调整 disposition。归属矛盾时隔离并查证，禁止改挂或覆盖原交易。上述快照修改和删除返回 23514 immutable_record，提交后插入新订单行返回 23514 line_at_creation。整笔回滚并核对原记录。
- 本次未增加运行组写权限。G28、G36、G40 的受限业务写入与真实渠道接线须另行复核。已试装的旧 G22 草稿校验值有变化，升级会返回 ErrDrift，禁止手工改摘要。

## G09 队列及票据边界

- G09 可以在首次升级前或之后独立安装。按 G21 使用专用 worker，授予 schema USAGE，执行 [runtime.sql](../runtime.sql)，撤销其对 gateway_requests 和 attempts 的 INSERT，再由 owner 加载 [queues.sql](../../internal/store/recovery/queues.sql)。安装后在同一维护窗口重跑 Upgrade。升级器不创建、清空或重授权队列。
- 只有两张队列表都不存在时才按未安装处理。已安装时，在写屏障内单独锁表，对照 PG16 结构指纹和 [权限清单](recovery.sql)，按实际授权识别唯一 worker。两张表、列、约束、索引、worker 的表级与列级权限以及 outbox 发布权限都必须匹配。专用 worker 不继承其他组或持有管理权限。首次核验后记录 recovery_worker，后续移除整组队列或换角色均会停止升级。未知对象仍纳入主目录检查。
- 本版以 G21 为升级起点。未验收的旧 G22 开发稿与本稿脚本摘要不同，旧稿试装库会按漂移拒绝。不得手改迁移记录放行。
- WS 签发时只写票据摘要。插入和消费都在原短事务锁定用户、组织、项目、成员及会话，锁后检查会话安全版本、当前组织、上下文版本、撤销和期限。切换组织须递增 context_version。已有票不会阻止后续切换，也不能随会话迁移。消费调用 `consume_ws_ticket(票据摘要, 预期Origin, 预期用途)`，只有返回一行且事务提交成功时才接受所返回的绑定。零行、约束失败或提交结果不明均拒绝。禁止将票据放入 URL 或日志。
- 该函数按调用者权限运行，未对 PUBLIC 或现有业务组开放。G35 接线时须另审最小执行权限、Origin 校验、握手时限和逐消息授权。不得使用 owner 运行服务。

## 核验与回退

```sql
SELECT version, source_commit, installed_schema, installed_by, checksum, definition, recovery_worker FROM phase2_migrations;
SELECT batch, count(*) FROM legacy_manifest GROUP BY batch ORDER BY batch;
SELECT origin, count(*) FROM request_origins GROUP BY origin;
SELECT count(*) FROM gateway_requests g LEFT JOIN request_origins o USING(request_id) WHERE o.request_id IS NULL;
SELECT count(*) FROM retail_holds h JOIN legacy_manifest l USING(request_id);
SELECT e.tenant_id,e.entry_id,e.currency FROM journal_entries e LEFT JOIN journal_lines l
    USING(tenant_id,entry_id,currency) GROUP BY e.tenant_id,e.entry_id,e.currency
    HAVING count(l.line_no)<2 OR sum(l.signed_nanos::numeric)<>0;
```

最后两个计数须为零，最后一组须为空。另比对每个 USD 账户、旧请求和尝试 ID、分录及未决年龄。错配或撤权异常时停止新商业准入与履约，隔离在途操作，保留撤权、回调收件、查证、恢复和原价目。仅回退已隔离的非商业二进制或路由。保留全部表与审计，不降表、不清库、不释放未知费用。按修订 2 第五节逐请求复核，差异清零并获负责人确认后方可重新切换。

隔离复测设置仅指向本机独立 PG16 的 `TEST_DATABASE_URL`，库名 `gateway_ledger_test`，执行 `go test -v -count=1 -race ./test/phase2/g22/...`。夹具使用随机 schema 和专有组角色，退出时仅销毁自己创建的对象。协议向量还使用 Ruby 标准库，缺 Ruby 直接报错。
