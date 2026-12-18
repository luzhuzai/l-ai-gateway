## 09　LQUIC 集成、控制面与故障处置

### LQUIC 固定版本与扩展边界

基于 [53a4161](https://github.com/luzhuzai/LQUIC/commit/53a416180b3db247d83da84c0640bc0b479949fc) 设计，模块声明 Go 1.26.0，仓库有 go1.27.5 工具链指示。新仓在 G13 中通过以下命令解析确切模块版本，提交 go.mod 与 go.sum。依赖拉取需环境可访问可信模块源。若临时使用本地 workfile，CI 必须再以 GOWORK=off 验证，禁止提交个人绝对路径。

```bash
go get github.com/luzhuzai/LQUIC/http3@53a416180b3db247d83da84c0640bc0b479949fc
go mod tidy
GOWORK=off go list -m -json github.com/luzhuzai/LQUIC
go mod verify
```

先写 import 和集成测试文件再 tidy。以下是接线示意，生产接入还要设置 TLS、准入、QPACK 限额和关闭流程。

```go
// h3 "github.com/luzhuzai/LQUIC/http3"
// lquic "github.com/luzhuzai/LQUIC"
func newH3(shared http.Handler, cert *tls.Config,
    q *lquic.QUICConfig, maxActive int) *h3.Server {
    s := h3.NewServer(h3.RejectEarlyData(shared), cert.Clone(), q)
    s.MaxConcurrentRequests = maxActive
    s.ReadHeaderTimeout = 5 * time.Second
    s.ReadBodyTimeout = 15 * time.Second
    return s
}
```

`maxActive` 必须为经过容量核定的正数，仅覆盖 H3 server。另在共用业务层实施跨协议的实例级并发槽和数据库任务上限。TCP 使用等价的头大小和读写限制。H3 可用 Server.QPACK.MaxFieldSectionSize 限制展开头大小，并对业务幂等头配置 NeverIndex。测试证书配置受信 CA，不关闭证书校验。

| 仓库现有依据 | 本项目要做的事 |
|---|---|
| [NewServer / NewTransport](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/http3/http3.go#L119-L159) | 共享 Handler，客户端复用 Transport，独立实现 TCP 回退策略 |
| [AfterAbort 与 Context](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/http3/response.go#L296-L334) | 原样派生出站 Context，独立终结事务，验证兄弟流不中断 |
| [请求时限与优先级](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/http3/README.md#L35-L58) | H3 写期限从 dispatch 算起，长流改为逐次写入前刷新。Server.Stats 只能反映此入口 |
| [QUIC 时间与埋点](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/README.md#L255-L282) | 默认空闲 30 s。试验 MaxIdleTimeout 90 s、KeepAlivePeriod 10 s，核对对端协商值和 LB 空闲阈值，对照空闲成本。PING 不能替代业务截止 |
| [调度器](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/internal/transport/priority.go#L49-L101) | 同连接相邻待发 STREAM 帧可调度。跨租户公平性仍需外部准入。验证客户端后续 PRIORITY_UPDATE 不能抬升业务权限 |
| [生产评估](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/docs/http3_production.md) | 已有回环与互通结果，不能用作 AI 容量指标。G16 重新建立业务基线 |

首轮只对自研 SDK 白名单启用 H3。确认 UDP 健康后再考虑 TCP 响应广告 `Alt-Svc: h3=":443"; ma=300`。首次请求不得让 H2 与 H3 同时携带计费正文竞速。可以竞速建连，再选一条发出。若客户端已发送，不能换协议重放。无条件禁用付费请求早期数据。退回 H2 时同时停止新 H3 选择并处理广告缓存。

若继续研究优先级，先在自研 SDK 对同连接的交互文本、后台下载分别标 u=1 与 u=6，验证调度边界和饥饿。当前初始优先级在 handler 前解析。计划中的服务端可信覆盖、限制后续优先级变化及请求级 trace 关联应以通用接口独立提交给 LQUIC。本项目不得依赖其 internal 包，也不能把尚未发布的钩子列为首版前置项。

### 控制面、授权与限额

配置构建为不可变快照，包含版本、启用状态、模型映射、部署地区、令牌上限、价格版本和生效期、超时及熔断参数。由离线校验程序检查 schema、引用、金额溢出、重复 ID、允许的供应商域名与缺省值。管理端先写入候选版本和审计记录，按少量实例预热，再原子替换指针。旧请求持有旧版本至结束。紧急吊销 Key、部署或禁止地区在每次发送前单独复核，优先于旧快照。

- **首版管理。** 配置仓库评审加只读挂载，进程内重载，校验失败维持旧版。过期价目、密钥或授权无法确认时关闭受影响的新请求。回滚通过新版本重新发布旧内容，保留原价格版本和历史流水。后续控制面拆出策略、授权、预算调整、审计 API，与公网域名和凭证分离。
- **身份与密钥。** 网关 Key 使用可索引前缀和高熵随机段，只存校验摘要，支持轮换、撤销、权限范围与到期。供应商凭证通过密钥管理系统引用，按部署或项目隔离。网关不转发用户 Authorization、Cookie 或任意 base_url，严格限制出站域名、解析后地址与网络出口。公共入口限请求体和并发握手，受信代理才可传真实源地址。
- **请求与 Token 限速。** 本地先应用全局字节和执行槽上限，再按租户和凭据令牌桶限制请求。跨实例可加 Redis 原子令牌桶，按估算输入加输出上限预留 TPM，结算有证据时返还差额。限速状态和货币账独立。Redis 中断切保守本地限额，要求严格的统一限速策略直接拒绝。跨实例硬并发如有需求应另建带租约和 fencing 的共享槽，不把实例上限解释为全局上限。
- **数据最小化。** 默认日志不存正文、模型回复、凭证、原始幂等键、工具参数、堆栈中的敏感响应。会话内容由应用持有。测试语料使用合成数据。去重记录建议先保留到任务关闭和全部账务确认之后，首版不自动清理。对外启用前按客户约定设置去重窗口、审计保留、访问权限和删除流程。禁止对未决账务直接按时间删除请求头记录。
- **区域策略。** 单写主库确保幂等和预算顺序，状态查询需读到本次写入。跨区域切换先切断旧写主和出站，再核对复制落后、未决尝试和去重记录。不能证明无记录缺口时停止付费流量。异步副本直接提升可能导致重复发送。

### 可观测性与值班

`trace_id → request_id → attempt_id` 关联供应商 ID。任务和步骤作为受控追踪属性。可选记录连接追踪标识与 stream_id，不把会轮换的连接 ID 当计费身份。TCP、H3 共用单调时钟埋点。LQUIC StreamTrace 回调只入有界采样队列，缺少关联字段时标为不可用。SDK 端按 authority 可采集 ConnectionStats，不能把它当作每个请求的独立网络测量。

| 指标或信号 | 维度 | 首个处置动作 |
|---|---|---|
| gw_requests_total / gw_attempts_total | 协议、路由组、结果、原因 | 实际发送/请求突增时关闭 fallback，抽查 SDK 与代理重试 |
| gw_queue_seconds / gw_ledger_seconds | 阶段、事务种类 | 区分本地槽、连接池、热点账户行锁，先限流再查 pprof |
| gw_provider_first_content_seconds / gw_flush_seconds | 部署、协议 | 上游慢与下游阻塞分开定位，不能相减不同样本分位数 |
| gw_active_streams / gw_stream_buffer_bytes | 实例、协议 | 检查字节上限、慢读与未退出协程 |
| gw_cancel_seconds / gw_pending_oldest_seconds | 取消阶段、渠道 | 取消慢检查 Context，未决超过账单周期通知对账负责人 |
| gw_reconciliation_diff_total / gw_duplicate_send_total | 原因 | 任一未解释差异即暂停受影响的付费路由，保存证据 |

禁止以用户 ID、request_id、原始模型名和 tenant_id 直接充当高基数指标标签。需要租户排查时用有权限控制的结构化查询。隔离管理网络，pprof 不监听公网。

**恢复顺序。** 先关闭受影响的准入或部署，再按 deadline 排空已有请求，暂停可疑发布。查主库中 HELD、PENDING、outbox 最老记录和版本。只对可证明未发的 RESERVED 做条件释放；SENDING/STREAMING 过期进入待核。用上游请求明细核对账单，按修订号追加更正。检查冻结额、实扣额和并发计数收敛后再小流量恢复。数据库变更使用扩展、兼容、收缩顺序，回滚程序版本时保留流水表和新写数据。
