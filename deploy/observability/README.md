# G15 隔离联调与诊断

## 在本机复跑

使用空的私有目录、非 root 用户、PostgreSQL 16、支持 race 的 Go 工具链和可绑定回环 UDP 的主机。先把 PG16 的 bin 目录放入 PATH。以下命令仅用新建测试集群，禁止指向生产库。已缓存依赖时可另设 `GOPROXY=off`。服务端和客户端使用临时受信证书、随机测试凭据及两个回环合成上游，无需供应商账户。

```sh
(
  set -eu
  umask 077
  export GOWORK=off
  lab=$(mktemp -d /tmp/g15.XXXXXXXX)
  initdb -A trust --no-locale -E UTF8 -D "$lab/data"
  pg_ctl -D "$lab/data" -l "$lab/postgres.log" \
    -o "-k $lab -c listen_addresses='' -c max_connections=180 -c statement_timeout=15000 -c idle_in_transaction_session_timeout=15000" start
  trap 'pg_ctl -D "$lab/data" -m fast stop' EXIT
  createdb -h "$lab" gateway_ledger_test
  export TEST_DATABASE_URL="postgres:///gateway_ledger_test?host=$lab&sslmode=disable"
  python3 tools/plan.py check
  make verify
)
```

仅在上述私有目录和禁用 TCP 的临时集群内使用 trust。测试所有者需要创建 schema、创建角色和切换角色的权限。用例仅移除自己创建的随机 schema 和角色。退出时停库，目录留在本机。单独跑端到端测试可将 `make verify` 换成 `make e2e`。全量验证包含普通测试、race、vet、进程 smoke、PG 账本与恢复、H2、任务、切换、UDP/H3、SDK 实库和 parity。空库参数、不可用的 PG/UDP、集成套件为空或出现 SKIP 都会失败。无 PG 和 UDP 时可运行 `make fast smoke`，该结果仅覆盖快测。CI 的 pg、udp 各自启动一套只映射到回环地址的临时 PostgreSQL 16 服务。

要在单核调度下复查客户端主动断流，在上述子 shell 的 `make verify` 处运行以下命令。每批每个协议用独立网关，读取首个正文事件后关闭响应体，计数基准为合成上游确认的取消。每批每个协议应记录 120 个样本，两批合计 H2、H3 各 240 次取消和 240 个样本，丢弃为 0，四组账务差异均为 0。

```sh
GOMAXPROCS=1 go test -race -count=10 -run '^TestCancelAtFinish$' ./internal/observe
GOMAXPROCS=1 go test -count=2 -tags=parity_integration -run '^TestClientCancelSamples$' -v ./test/e2e/parity
```

## 管理面

默认只有结构化本地 slog 事件和进程内聚合。私有配置文件可选 `Observability` 对象，数据面没有遥测或发布路由。诊断和采集器只允许数字回环地址，使用独立网络命名空间，不做端口转发。文件、标准错误和采集器输出均限制运维权限，按测试窗口清理。不要把原始配置、令牌或 pprof 文件上传到 CI。

| 配置项 | 行为 |
|---|---|
| `Listen`、`TokenSHA256` | 两者同时设置。后者是独立高熵管理令牌的 32 字节 SHA-256 摘要，经标准 Base64 编码。最多 16 个连接、2 个并行抓取。 |
| `MetricsURL` | 每秒至多发一次 HTTP POST，正文为 Prometheus 文本累计快照。只向兼容该格式的本机接收器发送。 |
| `TraceURL` | 可选 HTTP POST，每次一个 JSON 对象。请求与尝试以 trace_id、request_id、attempt_id 关联，带起点、纳秒耗时、协议、配置版本、结果和原因。供应商、任务和步骤标识仅导出 SHA-256 前 16 字节的十六进制摘要。使用自定义 JSON 格式，接入 OTLP 需本地转换。 |
| `AuditDatabaseURL` | 可选独立 PG 只读角色，使用本机 Unix socket 或数字回环，指向同一测试库和 schema。每次抓取或推送时按需更新，至少间隔 15 秒，单连接，1 秒超时。建议只在一个实例上启用。 |

两个出口各有一个工作协程，超时 500 ms，不使用代理、不跟随重定向、不重试。指标只保留聚合值。追踪队列最多 64 项，满时丢弃新事件，停机可放弃余项。日志使用进程自身的 slog 输出，保持标准错误可写。账务发布仍由 G09 worker 独立完成，遥测不负责确认 outbox。

在隔离主机上为已有的合成网关配置生成管理配置片段及 curl 头文件。使用私有空目录，脚本不向终端打印令牌。

```sh
umask 077
python3 - <<'PY'
import base64, hashlib, json, secrets
token = secrets.token_urlsafe(32)
digest = base64.b64encode(hashlib.sha256(token.encode()).digest()).decode()
with open("observe.json", "x") as out:
    json.dump({"Observability": {"Listen": "127.0.0.1:6060", "TokenSHA256": digest}}, out)
with open("admin.header", "x") as out:
    out.write("Authorization: Bearer " + token + "\n")
PY
```

把片段合并到私有网关配置的顶层，以 `-config` 启动。无配置的健康检查进程不加载遥测。H3 继续使用 G13 的 `GATEWAY_H3_LISTEN`、`GATEWAY_H3_MAX_ACTIVE`、`GATEWAY_H3_CERT_FILE`、`GATEWAY_H3_KEY_FILE`。嵌入式调用方通过 `Server.ReloadPolicy` 向各副本发布同一份经评审的 test-only 路由策略。只对 Messages 双部署生效，保留适配器、模型、凭据引用、传输和时限配置。重复版本、已登记价格版本重定义及不兼容策略会被拒绝。独立命令行进程变更配置需滚动重启。

```sh
curl --noproxy '*' -fsS --max-time 4 -H @admin.header http://127.0.0.1:6060/metrics
curl --noproxy '*' -fsS --max-time 35 -H @admin.header \
  'http://127.0.0.1:6060/debug/pprof/block?seconds=10' -o block.pb.gz
go tool pprof -top block.pb.gz
```

只接受已认证的 GET。可选 block、mutex、profile、allocs、heap，seconds 必须为 1–30。进程同一时刻只开一个窗口。CPU 采集覆盖窗口，allocs 和 heap 取窗口结束时快照，锁和阻塞配置只在窗口内开启，结果为进程累计，必要时取前后差值。阻塞采样结束设回关闭，避免和其他采样器同时使用。未开放命令行、任意栈、符号查询或运行时 trace。

## 核对与处置

只读监测角色只需目标 schema 的 USAGE 和下列列的 SELECT。不要授予业务角色额外权限。G10 创建和取消任务仍需其既有列级权限，隔离测试分别在 [数据库夹具](../../test/e2e/parity/database_test.go) 内设置。这里不修改迁移或生产授权。

| 表 | 只读监测列 |
|---|---|
| attempts | attempt_id, request_id, ledger_event_id, billing_status |
| outbox | event_id, request_id, attempt_id, event_kind, created_at |
| budget_accounts | account_id, held_nanos, spent_nanos |
| budget_postings | account_id, held_delta_nanos, spent_delta_nanos |

- `gw_requests_total` 与 `gw_attempts_total` 分开统计。后者记录已预占尝试的收尾，包括未确认结果。对照 `gw_adapter_open_total` 和模拟端实际 POST。重复进入同一次尝试的 Open 会增加 `gw_duplicate_send_total`，需暂停对应路由并排查。
- `gw_queue_seconds` 的 admission_and_parse 含鉴权、等槽、上传和解析，pool_acquire 记录 app.New 的 pgxpool 获取连接耗时。`gw_ledger_seconds` 按调用区分。`gw_provider_first_content_seconds` 记录 Open 到首个非空文本，`gw_first_write_seconds` 记录到响应头提交，`gw_flush_seconds` 记录 Flush 调用。结合请求耗时、累计分配字节和 GC 暂停分布定位，不能直接相减分位数。
- `gw_active_streams` 按协议统计。共享的 `gw_stream_buffer_bytes` 取实际存活容量。
- `gw_cancel_seconds` 的 `task_apply` 记录任务取消事务耗时。`upstream_return` 从网关首次观察到取消计至上游返回后进入结算，排除结算事务。若异步回调晚到，在 Open 失败、关闭流前或进入结算时同步检查原上游上下文，保留首个时间戳。直到结算才观察到取消时，耗时可能接近零。客户端发起时刻和供应商实际断开时间需分别从两端取证。该直方图按实例和阶段汇总，比较协议时应分开实例。
- `gw_audit_up=0` 时未决指标不可用，先查只读角色和采集开销。账龄取原 PENDING 事件。超过账单周期通知对账负责人，不能按 TTL 释放。`gw_reconciliation_diff_total` 累计每次采样的分录净额与余额差异账户数及终结证据冲突，重复采样可重复计数。发现增长时关闭受影响准入，在固定快照运行 [四组核对](../../contracts/reconcile.sql)，按 G09 证据更正。聚合查询扫描分录，需在目标数据量上评估开销。
- `gw_telemetry_errors_total` 或 `gw_telemetry_dropped_total` 上升时检查本机接收器，必要时移除出口配置后排空重启。指标与追踪允许损失，不能据此判断实际发送、结算或重放请求。
