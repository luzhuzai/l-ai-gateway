# G16 对照压测复跑手册

**本目录仅有单机 smoke。** 同机独立进程仍共享 CPU、内存和网络栈。这里的请求率是输入，不能用来选容量、决定协议优劣或放量。全程使用合成数据。基线为 `d6bf48d4f796905c2dd7aa596dc8a3f90cbcd204` 加本卡补丁，详见[验证记录](../../../reports/G16.md)。

## 从仓库根目录复跑

Go 1.26 以上，Python 3，需允许本机回环 TCP 和 UDP。先准备依赖，实验时固定模块版本和 CPU 配额。以下命令在新建的私有临时目录输出结果，不会覆盖仓库内的样本。

```sh
umask 077
out=$(mktemp -d)
export GOWORK=off
go mod verify
go build -trimpath -o "$out/bench" ./bench
make bench-smoke > "$out/smoke.json"
go test -count=1 ./bench/...
python3 bench/check.py "$out/smoke.json"
python3 bench/test_check.py
```

- [smoke.json](smoke.json) 对三条路径分别发出 8 次，固定种子 31、4 个正文事件、50% 首正文后取消。实际走 G04 认证、解析以及固定地址的 G03 转发，保留只有角色的首帧。此模式不启用账本。
- [underdrive.json](underdrive.json) 为负例。执行 `"$out/bench" -path=h2 -n=100 -rps=1000 -workers=1 -cancel=0 > "$out/underdrive.json"` 应返回 1，保留所有计划行。校验器也应拒绝这份文件。
- [credit-limit.json](credit-limit.json) 为单连接流额度负例。400 ms 内 SDK 发起 120 次，LQUIC 入口仅确认 100 次，另 20 次迟到。全部完成后仍判无效。实库中的 `make bench-window` 会实际重跑，并检查伪造通过的 JSON 也被拒绝。
- [late-cancel.json](late-cancel.json) 和 [reconcile-failure.json](reconcile-failure.json) 是两份提前停止的实库负例，分别展示取消未传到上游、第二轮只读对账返回一条差异。两份都必须保留证据并返回非零，不能计为通过。
- [pg-smoke.json](pg-smoke.json) 和 [rounds.json](rounds.json) 使用一次构造的 `app.NewTaskHandler` 和真实 PostgreSQL。前者 1 轮，后者 3 轮并启用性能采样。每轮各跑单租户和 4 租户，每组有 3 个协议档。每档 16 次。
- [reference.json](reference.json) 是 300 ms 首正文延迟、40 ms 间隔、200 个事件的实库回环。每协议一条完整流、一条主动断流。留存文件只调整 JSON 排版。复核全部正例可执行 `python3 bench/check.py docs/results/g16/smoke.json docs/results/g16/pg-smoke.json docs/results/g16/rounds.json docs/results/g16/reference.json`。

### 私有实库

需要 PostgreSQL 16 的 `initdb`、`pg_ctl`、`createdb` 在 PATH 中。仅在非特权用户私有目录创建临时集群，禁用 TCP。运行前确认临时空间充足。复用上一步的 `out`。以下子 shell 结束时停库，目录留给运行人检查。

```sh
(
  set -eu
  unset PGHOSTADDR PGOPTIONS PGSERVICE PGSERVICEFILE PGPASSWORD PGDATA
  export PGHOST="$(mktemp -d /tmp/g16.XXXXXXXX)" PGUSER=gw_bench PGPORT=56360
  initdb -D "$PGHOST/data" -U "$PGUSER" -A trust --no-locale -E UTF8 >"$out/init.log"
  pg_ctl -D "$PGHOST/data" -l "$out/postgres.log" -w -t 20 \
    -o "-k $PGHOST -p $PGPORT -c listen_addresses='' -c statement_timeout=15000 -c idle_in_transaction_session_timeout=15000 -c max_wal_size=64MB -c min_wal_size=32MB" start
  trap 'pg_ctl -D "$PGHOST/data" -m fast -w -t 20 stop' EXIT
  createdb --maintenance-db=postgres gateway_ledger_test
  export TEST_DATABASE_URL="host=$PGHOST port=$PGPORT dbname=gateway_ledger_test user=$PGUSER sslmode=disable"
  make bench-window
  make bench-audit
  make bench-pg > "$out/pg-smoke.json"
  "$out/bench" -pg -probe -slots=4 -pool=2 -n=16 -tenants=4 -rps=120 \
    -rounds=3 -profiles="$out/profiles" > "$out/rounds.json"
  "$out/bench" -pg -n=2 -rps=2 -events=200 -first=300ms -gap=40ms \
    -cancel=50 -framing='' > "$out/reference.json"
  python3 bench/check.py "$out/pg-smoke.json" "$out/rounds.json" "$out/reference.json"
)
```

每次仅在随机新建的 schema 中执行仓库的 001、002 和 runtime，业务池以 NOLOGIN 受限角色执行。监测连接独立，按数据库与本轮专属 application_name 限定采样。排空后运行[四组对账](../../../contracts/reconcile.sql)，并逐笔检查身份、物理序号和金额。正常退出只移除该次的 schema 和角色。异常中止先停本次发压并检查私有集群，保留证据，切勿清空共享库。不可将生产、含其他业务数据的库或真实供应商接入本实验。

手动复现流额度限制时，在上述实库子 shell 内运行下列命令。用 `h2` 和 `quic-go` 替换路径可做对照。单连接可用流数受版本和服务端设置影响。

```sh
rc=0
"$out/bench" -pg -path=lquic -n=120 -rps=300 -workers=128 -slots=128 \
  -cancel=0 -first=900ms -gap=40ms > "$out/credit-limit.json" || rc=$?
test "$rc" -eq 1
if python3 bench/check.py "$out/credit-limit.json"; then exit 1; fi
```

### 取消竞态和异常复查

在上面的实库子 shell 内复现合包竞态。每轮计划十次，客户端读到第一条正文就取消。G03 可以先完成发送，网关也可能已经取得最终用量。实际结算与待核笔数随调度变化。首轮取消未传播时不启动第二轮。

```sh
rc=0
"$out/bench" -pg -path=h2 -rounds=3 -n=10 -rps=10 -cancel=100 \
  -events=2 -framing=merge > "$out/late-cancel.json" || rc=$?
test "$rc" -eq 1
if python3 bench/check.py "$out/late-cancel.json"; then exit 1; fi
```

`make bench-audit` 另在私有临时目录放置只读 SQL 夹具，第一轮为空，第二轮第一、四组各返回一行，检查两组均留在报告里、第三轮未启动、输出没有原始查询行。夹具不会写入仓库合同。独立留样只在第一组注入一行。

发现异常时，程序先排空当前档，停止后续档，在清理前把已完成档和异常档写入同一个 JSON。用 `Issues` 定位异常，按 `Rows` 的计划位置和 `PhysicalNumber` 查逐笔上游终态、尝试状态和金额。`ReconciliationChecked=false` 说明对账未完整执行，此时不能把零计数当作通过。对账结果只保留合同顺序的四组行数，不输出 SQL 行或请求 ID。

默认清理本次 schema 和角色。若需要查询原始流水，可在私有库运行时加 `-keep-on-audit-failure`。仅在账务复核异常时保留 schema 与 NOLOGIN 角色，名称只写入标准错误。报告写入返回错误时也保留现场。连接照常关闭。复查时按 G03 序号查询 attempts 的 provider_request_id，核对 outbox 和 budget_postings。结束后仅移除当次创建的 schema 和角色。勿清空数据库或按日志重发。

## 结果口径

A 为 Go SDK → net/http H2 基线，B 为同一 SDK → quic-go H3，C 为同一 SDK → LQUIC H3。B/C 客户端均为 G14 的 LQUIC。三入口共享同一实例、证书和策略，按实际监听地址验证 Host、TLS ALPN 和协议后映射到同一测试 authority。客户端仅信任当次自签证书。按种子轮换协议顺序。SDK 发起回退、协议不符、缺少入口确认、未排空、错误或账实不符均不通过。网关命令只输出 JSON，失败还会在标准错误说明原因。无结果或非零退出不可计为通过。

**G16-v3** 在顶层保留 Path、Tenants 和 Rounds。校验器据此逐轮核对路径与租户组合，拒绝缺档、重复档、缺失等待数据和小样本 P99。v1、v2 缺少全部或部分逐请求证据，需用同一版本的三个进程重跑。

发送窗口按预热、稳态分别计算，包含起点，排除终点。工作进程完成客户端和计划准备后返回 `"ready"`，网关先启动单调时钟，再写入 `true` 释放工作进程。后者收到信号后开始本地计时。两个进程分别计算偏移，不相减跨机时间戳。远端执行器需支持这次双向握手。

| 字段 | 读法 |
|---|---|
| Plan、Rows | 全部时长为 ns。每个计划位置保留一行。Planned 是相对本地单调起点的到达时间，Started 是 SDK 发起时刻的同源偏移。超出并发上限或发压窗口不排队补发，记录 missed。Tenant 为合成下标。 |
| TransportWritten、GatewayArrival | H2 取发压端 httptrace.WroteRequest 成功回调。两条 H3 路径的 LQUIC 客户端无此回调，省略写出时刻。三条路径均在网关等待入口槽之前记录到达偏移，用响应请求 ID 逐笔匹配，输出前移除 ID。 |
| Warmup、Steady | Planned = Launched + Missed，Launched = Sent + Late + Unconfirmed。Launched 计 SDK 发起。Sent 要求发起与发送证据都在本组窗口内。H2 以写出为准，H3 用到达偏移作发送时间的保守上界。Late 表示证据在截止时刻或更晚，含可能已发送但迟到的 H3。缺失或矛盾的观测计 Unconfirmed。各组只核算自己的计划行。 |
| ArrivalsInWindow、LoadValid、Issues | ArrivalsInWindow 按本组入口时间独立计数。控制信号或网络延迟会使 H3 发送量估计偏低。Sent × 100 ≥ Planned × 99 且无未确认项才可有效。排空后的 Gateway.Arrivals 只核对发起总数，无法补齐窗口内少发。异常结果保留分母，退出非零。Capacity 始终为 not_evaluated。 |
| 结果与积压 | Launched = Completed + Rejected + Timeout + Failed + Cancelled，包含迟到的调用。Accepted 统计收到 200 的调用，NoContent 统计已发起且没有正文的调用。取消配额在两组分别向下取整并固定随机位置。OutstandingAtEnd 为窗口末尾尚未结束的调用，含跨窗口调用。 |
| HeadersAfter、TTFT、ScheduledTTFT | 从 SDK 起点计响应头和首个非空正文。忽略角色、空正文、心跳。ScheduledTTFT 加上计划到实际发起的等待。只有完整、按序、用量正确且正常结束的请求进入成功延迟分布。中途取消或失败产生的首字仍保留在原始行中。 |
| MaxGap、LaunchLag | 每条完整流取相邻正文解析的最大间隔，再跨请求统计。LaunchLag 为已发起调用的调度滞后。分位数取上取整秩，少于 10,000 个样本不输出 P99。Count 为零表示无样本。保留逐行原值可重建分布。 |
| Gateway.Wait、Signals | Wait 仅累计基准网关在共享 Handler 前等待独立 slots 的时间，等待上限 1 秒。G15 的 admission_and_parse 包括原网关准入和解析。二者各自呈现。Signals 为该档排空后的计数、耗时之差，含预热。cancel_to_upstream_return 从网关首次观察取消到上游返回后进入结算，Upstream.Cancelled 来自另一进程的独立确认。 |
| Waits | PoolEmptyWait、PoolEmptyAcquires 是 pgx 连接池为空时等待成功取得资源的累计时间和次数，可能包含建连。PoolAcquireTime 含所有成功获取。每 5 ms 尝试采样 pg_stat_activity、pg_locks 和 pg_blocking_pids。PeakBlocked 是同时受阻的后端峰值，OldestObservedWait 是观测到的最长锁等待年龄。采样可能错过短等待，不能把采样次数当作阻塞请求数。 |
| Upstream、LedgerCumulative | Physical、Complete、Cancelled、Flushed 为本档物理调用、完成、取消、已刷出正文事件数。PhysicalNumber 关联 G03 序号。账务为本次进程各档累计数，含预热，用相邻快照作差可还原各档。金额为 USD nanos，预占按尝试计一次。PendingNanos 仍冻结，实际费用未知。 |
| ClientCancelled、UpstreamOutcome、Attempt | ClientCancelled 记录客户端实际调用取消，Outcome 记录 SDK 返回结果。实库档通过请求、租户、项目、身份和 G03 序号关联 Upstream.Outcomes，独立保留上游终态以及账本的 Status、BillingStatus、ReservedNanos、ChargedNanos。无库快测仅在档级核对取消传播。 |
| ClientCancellations、CancellationMisses | 分别计客户端实际取消及上游未确认断开的次数。传播未达标单独记 cancellation_not_propagated。即便账实相符，整档仍然失败。 |
| CancelledSettled、CancelledPending、CancelledChargedNanos | 实库档含预热的取消请求中，已结算数、待核数与已确认实扣总数。按取消请求分组统计最终金额，无法据此推断扣款和本地取消的先后。PENDING 的实扣字段为零，费用仍未知。 |
| Before、After | 网关进程的堆、累计分配、GC 次数、协程和 RSS 快照。RSS 来自 ps，缺少时不报告。负载端和上游均为单独进程。网关进程还承担监测、收集子进程 JSON 和对账，分析 CPU 时需区分这些开销。 |

`-probe` 只用于 V48。监测连接预先锁住第一租户的测试预算行。当采到锁等待且网关出现排队时回滚释放，另设首个活跃请求后 250 ms 和启动后 5 秒的释放上限。单租户和均匀多租户保持相同请求计划、池、入口槽和锁定对象。每个租户有独立 SDK，连接数也随租户数变化。该实验验证信号区分能力，不推断租户分布的净性能影响。正常阶梯实验关闭探针。


## 隔离机逐档运行

以下步骤尚未在三台机器上验证。先在授权的封闭实验网建立发压机、网关机、合成上游机和独立的数据库监测条件。为每个角色构建同一提交的二进制，固定 CPU 配额、Go 版本、证书策略、连接池、日志采样、策略版本和测试上游。记录二进制校验值、机器型号、网卡、FD 限额、网络路径和数据库位置。每个进程本地使用单调时间，不跨机器相减时钟。

1. 在网关机从仓库根运行控制程序。使用 `-pg`，沿用上面的本机专库或受控的本地 Unix socket。生产域名、凭证与公共出口不应出现在实验网内。网关的 TCP 和 UDP 监听均选临时端口，只允许专用发压机访问。诊断始终绑定回环。
2. `-load-runner` 与 `-provider-runner` 各接受一个可执行文件路径，程序传给它们的唯一参数分别是 `-role=load`、`-role=provider`。用实验室现有的认证通道在对应机器启动同一二进制并原样双向转发标准输入输出。仅允许预先固定的主机和程序。配置由 stdin 注入，含一次性合成凭据，禁止保存管道或把配置放入命令行。不得在 stdout 混入欢迎语。子进程仅继承 PATH 和显式设置的 GOMAXPROCS。先验证进程隔离、管道保密、断开即终止远端进程及超时。
3. G03 与应用的合成上游限制为回环。上游执行器需为本次运行独占网关机与上游机两侧相同的回环端口，通过受控专用转发把网关本机该端口接到上游机同端口。用 `-provider-port` 指定它，确保上游就绪后才转发启动消息。转发必须传播单连接关闭，不能缓冲 SSE。将转发开销计入实验条件。未提供两个执行器时默认在同机启动子进程。
4. 先跑短档，核对三机记录、ALPN、取消、实际发送和账务，再从 10 请求/秒开始逐档翻倍。每次调用按每条路径预热 120 秒、稳态 600 秒。以下示例放在上面的隔离库子 shell 运行，三个变量由实验室指定。默认关闭故障探针和性能采样。稳态仅看 Steady 和对应行，服务器累计值包含预热。

```sh
: "${LAB_IP:?private IPv4}" "${LOAD_RUNNER:?absolute executable}" "${PROVIDER_RUNNER:?absolute executable}"
for rps in 10 20 40 80 160; do
  for round in 1 2 3; do
    file="$out/rate-$rps-round-$round.json"
    "$out/bench" -pg -bind="$LAB_IP" -load-runner="$LOAD_RUNNER" \
      -provider-runner="$PROVIDER_RUNNER" -provider-port=25431 \
      -rps="$rps" -warmup=$((120*rps)) -n=$((600*rps)) -workers=2048 \
      -events=200 -first=300ms -gap=40ms -framing='' -cancel=0 \
      -seed=$((30+round)) -rounds=1 > "$file" || exit 1
    python3 bench/check.py "$file" || exit 1
  done
done
```

- 三轮分进程运行，轮次由文件名标识，种子依次为 31、32、33。各文件的 Round 从 1 开始，账务独立累计。160 RPS 每次含三路径共 3 × (19,200 + 96,000) = 345,600 个位置。合并三轮将超过 100 万上限。
- 安排档位时保留请求上限和排空时间。每次调用最多 100 万个计划位置、累计 24 小时发压窗口。超过上限拆分路径或轮次，并记录随机种子、顺序和文件名。分开运行 `-cold`、复用、`-cancel=50`、`-tenants=4` 等组。workers 限制客户端在途调用，不保证单连接流数。精确的每连接分桶仍需连接级观测。
- 暂停于第一个不稳定档，先看 LoadValid、漏发、调度滞后、发压机 CPU、FD、网卡及积压。未达到计划 99% 时增强发压端重测。容量不足、限流、超时和错误须独立归因。若有重复物理调用、未解释的冻结或对账差异，停止实验并保留失败证据。在相邻有效档间细分，单个主要分桶至少 10,000 个有效样本且至少三轮后才讨论 P99，方向不一致就追加样本。
- 网络损伤全部由实验室在隔离网络单独管理。仅允许发压机与网关机**专用测试接口上匹配对端的业务流量**，排除管理、转发、上游、PG 和其他租户。先保存现状并验证撤销，再测无损基线、额外 RTT 50/100/200 ms（两端各一半）、单向丢包 1/3/5% 和独立并发下载。实测每档双向延迟、丢包和带宽，确认上游未被损伤。每档恢复并复查。没有隔离条件则保留未跑项。仓库命令不配置网卡、路由或系统流量整形。
- 定位开销时单独复跑一条路径一档，设置 `-profiles="$out/新目录名"`。CPU 与锁、阻塞采样只在该次测量期间启用。堆和协程在入口流排空、进程尚未停止监听时采集。用 `go tool pprof -top "$out/profiles/cpu.pprof"` 分析，另读 allocs、heap、mutex、block、goroutine。分配速率使用分配计数差除以实际时间。进程内累计的等待可以超过墙钟时间。分布之间不可直接相减分位数。
- 对照[压测设计](../../benchmark.md)及[运行约定](../../operations.md)。本卡未引入 G18 边缘层，未开启任何真实付费验证。
