# LQUIC AI 网关详细设计

设计评审稿 v1.0 · 2026-12-18 · 面向 Go / C++ 后端、平台和测试工程师

## 01　先跑通一条付费请求

第一条验收链路选「一个租户通过 HTTP/2 或 HTTP/3 发起文本 Chat 请求，接收 SSE，中途主动取消，查询最后一笔用量」。这条链路同时检验鉴权、协议适配、幂等、预算、网络取消、账务恢复。先在本地可控上游跑通，再接真实测试账户。

**业务边界。** 假设首批使用方是内部平台的多个项目，预算按供应商成本控制，币种 USD。平台持有供应商服务端凭证，租户拿网关 Key，业务 Agent 自己保存合法会话上下文、执行工具。首版仅在单个写区域运营，账本按累计额度工作。对外售卖需要另建零售定价、余额、支付退款、发票与客户账，不可拿内部成本表直接扣客户余额。

| 决策 | 首版落地 | 升级条件 |
|---|---|---|
| 代码归属 | 新建网关仓库，用 Go module 固定 LQUIC，保留其独立演进 | 发现通用协议缺口才向 LQUIC 单独提改动 |
| TCP / UDP | 同一个 Go 服务，TLS H1/H2 用 net/http，UDP H3 用 LQUIC，注入同一 Handler | 已有 C++ Envoy 时由它接 TCP，保留 Go 内部监听。两种 TCP 拓扑择一 |
| 模型接口 | Chat 文本子集，一次一个候选，先 OpenAI，再验证 Anthropic Messages 的等价子集 | 工具调用、Responses、图片、嵌入各自扩协议并单独验收 |
| 核心复用 | 自研请求生命周期、预算和适配器边界。可在适配器内部验证 Bifrost 等库 | 能禁用隐式重试、能拿到原始 usage/请求 ID、可取消、实测资源可控才替换 |
| 数据 | PostgreSQL 16 主库统一写额度、状态、凭证引用和可靠事件 | Redis 用于集群软限速。分析量上来后再接 Kafka / ClickHouse |
| 运维 | 一个 gateway 二进制、一个同仓 worker 子命令、一个配置校验子命令 | 配置发布频繁再引入独立 controller 与 etcd。无逐请求远程配置读取 |
| C++ | 需要统一证书治理、边缘过滤时用 Envoy。基线不增加 cgo 或额外 RPC | pprof / perf 证明热点，微基准与端到端同时受益，再试原生组件 |

### 分阶段交付边界

- **M0 合同。** 固定协议、DDL、状态机、错误码、测试向量和 Go 模块，做一个可故障注入的上游。
- **M1 闭环。** H2 首个适配器、预算、幂等、取消、异常恢复。仅本地和受控测试。缺少任何一笔费用的解释都不能放行。
- **M2 双入口。** H3、任务 API、第二个适配器、受限降级、SDK、遥测。准备内部试用。
- **M3 上线验证。** 隔离环境真实联调、失效演练、H3 小流量灰度。C++ 边缘接入、工具协议和传输优化有各自独立的放量门槛。

**第一版不做**模型托管训练、工作流编排、通用工具执行器、跨供应商无损恢复、语义缓存和任意 URL 代理。这些能力分别牵涉数据保留、执行权限或恢复语义，提前加入会让计费验证无法隔离。

## 02　部署拓扑与代码所有权

<!-- ARCH -->
```mermaid
flowchart TB
  C["业务 SDK 或浏览器"] -->|TCP 443| T["Go H2 或 Envoy C++"]
  C -->|UDP 443| Q["LQUIC H3"]
  T --> G["统一 Go Handler"]
  Q --> G
  G --> R["认证、配额与路由"]
  R --> L["PostgreSQL 账本"]
  R --> A["模型适配器"]
  A --> P["供应商 HTTPS"]
  L --> W["恢复与对账 Worker"]
  V["已校验配置快照"] --> R
```
<!-- /ARCH -->

同域名可同时监听 TCP 443 与 UDP 443。生产可映射至 Pod 的 TCP/UDP 8443。直接接入模式两个入口在同一进程，共用 TLS 证书来源，各自克隆 TLS 配置及 ALPN。Envoy 模式由边缘进程终止 TCP，走受限的内部 H2 端口到 Go，UDP 由四层转发直达 LQUIC。不要把已经终止 H3 的 HTTP 流量再次交给 LQUIC 解码。多副本先验证 UDP 会话保持、CID 感知转发与排空。未验证连接迁移时，不能对地址变化承诺无损。

| 目录 | 所有权和入口 | 明确禁止 |
|---|---|---|
| `cmd/gateway`、`internal/app` | 进程启动、依赖注入、健康检查、优雅退出 | 在入口混入供应商分支 |
| `internal/access`、`internal/auth` | H2/H3、Key、可信代理、限速、报文上限 | 从自报租户头读取身份 |
| `internal/domain`、`internal/ports` | 纯值对象、错误和小接口 | 导入 HTTP 入口或数据库驱动 |
| `internal/engine` | 推进请求、计时、切换、取消、唯一终结者 | 长持数据库锁等待网络 |
| `internal/provider`、`internal/stream` | 编码、归一化事件、用量、背压 | 隐式重试、存储原始消息 |
| `internal/routing`、`internal/config` | 能力过滤、决策原因、快照发布 | 请求内拉取控制中心 |
| `internal/store`、`internal/task` | PostgreSQL 事务、配额、任务和操作幂等 | Redis 和 PG 各扣一次 |
| `internal/recovery`、`cmd/worker` | 未完成请求恢复、差异、对账与 outbox | 自动重发状态不明的上游请求 |
| `sdk/go`、`deploy/envoy`、`bench` | 客户端、C++ 边缘、独立压测端 | 代替服务端鉴权、预占或幂等 |

### 接口收敛

保持领域层不依赖外部框架。以下为拟议的 Go 端口形状，类型由 G02 定义，省略非核心字段。路由读不可变快照，成本取自服务端价目。每个 Attempt 有独立 Context、供应商 Request ID 和计价版本。

```go
type Router interface {
    Plan(context.Context, Intent, *Snapshot) ([]Candidate, error)
}
type Ledger interface {
    Reserve(context.Context, Reservation) (Lease, error)
    BeginSend(context.Context, Lease) error
    Finish(context.Context, Outcome) error
}
type Adapter interface {
    Validate(Intent, Candidate) error
    Open(context.Context, Attempt, Intent) (EventStream, error)
}
type EventStream interface {
    Next(context.Context) (Event, error)
    Close() error
}
type Sink interface {
    Emit(Event) error
    Committed() bool
}
```

`Intent` 含 principal、逻辑模型、消息、能力要求、输出上限、deadline 和可选 TaskRef。`Candidate` 含供应商、部署、物理模型、地区、价目版本和拒绝原因。`Lease` 持有 request/attempt、预占额及写入条件。`Outcome` 分开记录上游执行、下游交付、费用证据和终止原因。`Event` 为 Start、TextDelta、ToolDelta（后续）、Usage、Finish、End、Fault。End 是协议成功终点，单独 EOF 不算成功。所有实现须能由受控的时钟、ID 生成器和故障上游代替。

## 03　一次请求如何穿过网关

1. 入口生成内部关联 ID，校验 Host、方法、长度、内容类型和 Key。使用认证结果绑定 tenant/project/principal，忽略外部传入的内部路由头。拒绝重复 JSON 键、冲突头、未知字段和超限报文。
2. 将合法请求归一化，生成幂等键与请求摘要。先查同一身份的历史记录，重复调用只返回状态指针。该查询用于快速返回，并发安全由后续唯一约束保证。对无效请求不持久化正文。
3. 计算总截止时间，取服务策略、调用方更短时限和 task 截止的最小值。验证任务归属、step 和额度，执行不带费用的粗限速。选定配置快照，规划候选，预先验证消息能无损编码。
4. 获取有界本地并发槽，然后在一个短事务里先锁可选任务、创建或锁定 request、按次序锁定尝试与账户、检查余额、预占首个 attempt，记流水。入队时不冻结资金。幂等冲突的一方返原 ID，不再出站。
5. 另一个短事务复核任务、deadline、attempt 仍为 RESERVED，再转 SENDING。事务确认后只授权该持有者发一次。提交结果不明先查主库，不能猜测成功后发包。执行进程失联时新人只负责恢复账，不接管发送。
6. 适配器发起 HTTPS，解析事件。首个可交付内容出现前仍可返回正常 HTTP 错误。下游首次 WriteHeader、Write、Flush 或会隐式写头的调用之前置位 committed，写失败也不撤回。
7. 唯一终结者根据上游终点、取消和费用证据决定终态，提交用量、释放并发、写事件。成功流在状态已持久化后发出 `[DONE]`。非流式在完整响应通过校验和持久化后再发 200。最终网络写失败按投递失败记录，已经发生的成本保留。
8. 客户端断连沿 `r.Context()` 取消模型请求。最后的账务写使用独立且有超时的清理 Context，不能复用已经取消的请求 Context。清理失败由 worker 标记待核，禁止默默遗失或重新请求模型。

### 一处容易混淆的状态边界

| 发生时刻 | 允许的处理 | 可观察结果 |
|---|---|---|
| 入站验证失败 | 400/401/403/413/422，不创建计费尝试 | 出站 0 次 |
| 已授权但事务未提交 | 失败回滚。唯一键冲突重读，连接丢失先确认提交 | 已存在则返回 409 + 原指针 |
| RESERVED 时主动取消 | 条件更新取消与释放，之后 BeginSend 必须失败 | 0 成本，保留尝试记录 |
| 明确未执行且未向客户端提交 | 在剩余时间、次数、预算均足够时可尝试下一个候选 | 新 attempt，旧账先释放 |
| 可能已执行，尚无内容 | 502/504，保留证据和预占，费用待确认 | UNKNOWN 或取消 + PENDING |
| 已发出内容后出错 | 有条件写 `event: error` 并关闭，无成功标志 | 禁止切换生成者，客户端识别截断 |
| 上游完整成功，末尾客户端断开 | 记录完成与投递失败，按确证用量结算 | GET 可查执行状态，不承诺内容重放 |

**竞态处理。** 每次执行只有一个串行事件循环写响应。取消回调只发信号并关闭上游读，不能并发写响应或扣费。以事务条件更新和唯一事件键兜底。若先收到可信的完整终止证据，后到的取消只影响投递；反之先终止执行，再到的可信账单作为补差事件处理。
