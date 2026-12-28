# G22 数据字典与唯一约束提案

本表是领域模型，尚未生成可执行迁移。仅针对独立测试租户、合成上游与支付沙箱，保留后续渠道协议边界。数据库建议 PostgreSQL 16。除明确共享的目录定义，其余业务行携带 tenant_id。项目资源按 (tenant_id, project_id) 复合外键绑定，项目内身份和业务请求继续校验 principal_id。主键均为不可猜测的内部 ID，显示别名不能用于鉴权。所有时间采用带时区时间戳。服务端对全部金额执行范围与舍入检查，禁用浮点记账。

## 用户、项目、授权与控制面

| 资源 | 关键列 | 唯一约束和失败处理 |
|---|---|---|
| users / identities | user_id、issuer、subject、status、profile_version | (issuer, subject) 唯一；邮箱变更不能触发账号自动合并 |
| tenants / memberships | tenant_id、user_id、state、revision | 每组织每用户一个当前成员关系。移除最后一个 Owner 前锁定组织并校验剩余人数 |
| projects | tenant_id、project_id、slug、environment、state | (tenant_id, slug) 和 (tenant_id, project_id) 唯一；停用项目禁止新预占，历史账保留 |
| role_bindings | tenant_id、project_id 可空、subject_kind、subject_id、role_id、expires_at | 当前授权组合用 NULLS NOT DISTINCT 去重。组织与项目角色范围独立，过期拒绝 |
| service_accounts | tenant_id、project_id、principal_id、status、auth_revision | 归属复合唯一；轮换同服务账号下密钥不改变幂等主体 |
| credentials | key_id、public_prefix、verifier、verifier_version、scopes、models、ip_cidrs、expires_at、limit_nanos、revoked_at、family_id | 前缀定位凭据，校验器不保存明文。轮换窗口共享 family 预算，禁止双倍额度 |
| ws_tickets | ticket_digest、session_id、project_id、origin、expires_at、consumed_at | 一票一行，条件更新要求未消费、未过期且上下文匹配；影响行数必须为 1 |
| control_operations | tenant_id、principal_id、operation、resource_ref、key_digest、input_digest、result_ref | 前五列组合唯一。请求摘要不同即冲突，结果引用禁止保存 Key、票据或支付秘密 |
| audit_events | actor、effective_subject、tenant_id、resource、action、reason、before_digest、after_digest、request_id、time | 追加写入。高风险操作需独立审批，敏感值脱敏，记录拒绝原因 |

## 商品、用量与两类资金

| 资源 | 关键列 | 唯一约束和失败处理 |
|---|---|---|
| offers / retail_prices | sku、offer_version、model、unit、price_version、currency、valid_from/to、rounding_mode | 已发布版本不可变。同一合同及价目维度的有效时间不能重叠，确认币种及计量维度 |
| gateway_requests / attempts | 一期 request_id、attempt_id、key_hmac、attempt_no、price_version | 复用原唯一键。禁止对已有请求重复预占客户资金。一次 request 允许多次合规 attempt，不确定执行时禁补发 |
| retail_holds | tenant_id、request_id、price_version、upper_nanos、currency、state、settled_nanos | 每个请求一笔客户预占，终结与后续补证分离。禁止以供应商账单修订直接提高客户收费 |
| entitlement_lots / allocations | lot_id、tenant_id、source_kind、source_id、grant_nanos、used_nanos、held_nanos、refund_held_nanos、expires_at | (source_kind, source_id, benefit_line) 唯一发放；(request_id, lot_id) 唯一分配。先锁账户再按固定 lot_id 锁批次。并发冻结、已用、退款锁及已退不得超额 |
| usage_facts | request_id、attempt_id、meter、revision、source、quantity、evidence_ref | 同尝试同计量维度和来源版本只入一次。累计快照不能逐帧相加；同版异值隔离 |
| journal_entries / journal_lines | entry_id、entry_kind、business_ref、revision、currency、line_no、account_id、signed_nanos | (entry_kind, business_ref, revision, currency) 唯一，分录主键 (entry_id, line_no)。按币种校验同凭证借贷平衡，调账只追加，原行不可改 |
| route_snapshots / decision_logs | plan_id、version、digest、evidence_epoch、approval_id、expires_at、request_id、attempt_id、reason | 每版本一份不可变快照，每次出站能反查实际选路依据。仅使用虚构配置和合成指标，无真实容量结论 |

客户账 CNY 纳元的初结只消费应收，剩余冻结返还原批次。供应商成本账沿用一期 USD 纳元，以合成用量独立入账。两者按 request_id 归集，汇率快照只用于分析。上游成本的模拟更正不改已锁定零售价。1 元为 10⁹ 纳元，1 分为 10⁷ 纳元，给用户展示时才按展示精度格式化。基于账单周期统一处理不足一分的尾差，订单不得逐请求向上取整为分。

## 付款、清分和售后

| 资源 | 关键列 | 唯一约束和失败处理 |
|---|---|---|
| orders | tenant_id、order_id、sku、offer_version、currency、amount_minor、payment_status、fulfillment_status | 订单分与商品快照不可变，前端返回页不能改变状态 |
| payment_attempts | order_id、payment_attempt_id、channel、merchant_ref、merchant_trade_no、state | (channel, merchant_ref, merchant_trade_no) 唯一。同一订单可有多次付款尝试 |
| callback_inbox | channel、merchant_ref、provider_event_id、raw_digest、received_at、state | 有稳定通知 ID 时按渠道商户和 ID 去重，缺失时保存原始摘要并依赖业务事实去重。合法通知先持久化再应答 |
| captured_payments | channel、merchant_ref、provider_transaction_id、order_id、amount_minor、currency、disposition | 渠道商户及交易 ID 唯一。订单只能有一笔主履约收款。第二笔真实成功独立记暂收并进入退回流程 |
| refunds / disputes | payment_id、refund_no、provider_case_id、amount_minor、state、revision | 退款单号在渠道商户内唯一；拒付独立按案件号和状态修订去重。退款结果未知保留原批次锁，不能换单号盲发 |
| settlements / reconciliation_issues | merchant_ref、batch_ref、line_ref、gross_minor、fee_minor、net_minor、currency、status | 渠道商户与账单批次行唯一；实收、手续费、退款、拒付、清算和银行到账分开核对 |
| invoices / invoice_allocations | invoice_id、tenant_id、period、order_id、amount_minor、state、original_invoice_id | 锁可开票来源，已开与申请中合计不得超可开额。红冲关联原发票，按主体和税务要求确定开票依据 |

## 事务与验收

1. 首次预占沿用一期 task、request、attempt 和账户锁序，新增客户控制行与批次采用全局固定排序。G22 画出订单、退款、授权和调用完整锁图，禁止反向获取同一组锁。一次短事务写双账预占、额度、事件。任一层失败全部回滚，网络操作不在锁内。
2. 模拟供应商获得已提交授权后才执行，结果已知时同事务写终态、资金与 outbox。未知时保留冻结和证据。旧观察者写入不能抢占新状态。重复按幂等键重放不重复出站、不重复解除并发。
3. 渠道通知和查单先归一成支付事实，再在同一事务锁定订单、识别交易、创建支付凭证和权益、追加事件。锁前不依赖前端金额。退款或拒付不能同时消费同一可退份额。
4. 负向验收包括过期上下文跨租户读、同组织两个浏览器并发删除最后管理员、改价中重试、回调与查单并发、两次真实入账但一次履约、部分退款与消费竞争、账单修订乱序和上游已执行而本地错误解冻。全部使用合成夹具。
