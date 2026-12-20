# G07 · SSE 流式响应与背压修复

**READY_FOR_REGRESSION** · 2026-12-19 · M1。可以进入联合回归。未执行 accept，未开始 G08、G13 或 G20。

## 1. 基线与权限

- 修复前 `main`，HEAD `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6`。修复前执行 `git status --short`、`git branch --show-current`、`git rev-parse HEAD`、`git log --oneline -15`、`python3 tools/plan.py check` 和 `python3 tools/plan.py status`，均退出 0。历史共 8 条，最新提交为 G05。G02 已验收，G03–G07 尚未登记验收，G08 等待五卡。
- 起始状态有 23 个已修改文件及 5 个未跟踪条目，含 G06、G07 的未提交实现。按 `git ls-files --cached --others --exclude-standard -z | xargs -0 shasum -a 256 | shasum -a 256` 得到 `e8e508876ab55142ce0a5f91f4dd723c947ac06b3d89fd898014c5e4f2aa8dd1`，与联合审查的工作树一致。原 G07 文件 SHA-256 前八位为 buffer.go c528b2d1、http.go cb705506、sink.go ae6e4e3a、wire.go d42b34e4、http_test.go f33452a2。不能只用 HEAD 还原这些文件。
- 仓库无 reviews 目录。专项评审取本会话的完整报告，联合审查取同项目会话「审查 G05-G07 跨模块架构」交付的 `G05-G07-joint-review.md`，重点核对第 3、5、7、8 节。核对原开发报告、AGENTS、README、架构、路由、API、运维、基准文档、两张任务卡、验收矩阵、OpenAPI 与 ledger.sql。联合报告的 G07 READY 仅覆盖当时已测路径，专项评审指出的额外竞争已独立复现。
- 本轮更改 G07 实现、测试、Benchmark 及本报告。两次获得用户单独授权，分别在 G04 的 `internal/access/tcp/server.go` 设置 H2 连接写保护，在 G02 的 `internal/ports/resume.go` 保留取消时的 Failure。保留 G04 原有 DisableGeneralOptionsHandler 改动。公共端口签名、HTTP 契约、依赖、配置文件、DDL、进度均未改。
- 期间其他工作更新了 G05、G06、部分测试、迁移和报告。本轮未编辑这些文件。联合探针实际使用了新增的 `internal/provider/openai/receipt.go`（复核时 SHA-256 前八位 837a1084），原始基线没有该文件。集成时须一起核对 G06 的 ReceiptStream 实现。
- 环境为 Apple M2、darwin/arm64、Go 1.27.3、CGO_ENABLED=1，另用已安装的 Go 1.26.0。离线依赖、固定合成事件、synctest 虚拟时钟、同步屏障、net.Pipe 与本机受信 TLS 回环。未使用随机业务数据。

## 2. 修复矩阵

| 原始编号与优先级 | 函数及资源 | 触发条件、根因与复现 | 修复与回归 | 状态 |
|---|---|---|---|---|
| G07-P1-001 · P1 | tcp.New、Sink.write，连接写者、Handler、额度及连接槽 | H2 底层完全停读，流级 RST 排在阻塞的 DATA 后。单流写期限到达后仍持有 131273 B | HTTP2Config.WriteByteTimeout 设为无写进展 5 s。TestV21HTTP2ConnectionStall 实测回收，TestV21HTTP2FlowControl、TestHTTP2CancelOneStream 验证单流隔离 | FIXED |
| G07-P1-002 · P1 | Budget.take、buffer.grow/drop、Sink.frame/interrupt，终止帧 | A 写完首帧全部退款，B 用尽剩余容量并阻塞，A 的 Fault 或 End 再次申请失败 | 从首帧容量连续保留 169 B 终止额度。TestV20TerminalUnderPressure 验证 Fault、End 和后续正文拒绝三种交错 | FIXED |
| G07-P1-003 / JR-02 · P1 | ports.ReadStream、G06 Receipt，执行证据与取消 | Next 已得到 Failure 或 End 后取消，原先只返回 ctx.Err。替身与实适配器回环分别复现 | G02 仅保留同次读取的类型化失败和取消原因，取消仍停止消费和续读。G06 并行版本以原 Stream 的 Receipt 保存完成事实。TestReadDeadlinePreservesFailure、TestJR02EvidenceAtCancellation、TestReceiptAtCancellationBoundary 均通过 | FIXED，限本轮验证的 G02 + G06 路径 |
| G07-P2-001 · P2 | buffer 编码、wire.content/event/jsonPart，堆分配及扫描 | 每次间接回调让两份 wire 逃逸，普通文本扫描两遍。BenchmarkSSE 每帧 3 次分配 | 直接调用编码方法，测量时识别无需转义的事件，第二遍直接复制普通文本，数字直接写入，缓存创建时间。实测 1 次分配 | FIXED |
| JR-10 · P3 | stream.New、Sink.Close、ports.Sink，清理所有权 | 仅保留接口，非流式提前返回未交付终点会丢失 Close。TestAbandonBufferedOutput 已覆盖显式关闭 | 保留具体 Sink 的幂等 Close，新增取消自动清理和 Close 等待。TestCancelIdleAndDrain 验证多流释放。未来 G08 工厂仍须立即 defer 具体 Close | FIXED（G07 生命周期）。工厂接线 DEFERRED 至 G08 |

联合 JR-01、JR-03 的最终用量来源和结算后交付记录由 G02/G06、G02/G05 分别负责。G07 保留先持久化后 End，报告本地交付错误，不自行判断费用或落账。JR-04–09 无 G07 实现归属。本轮没有代表其他卡判定这些问题已关闭。未发现专项报告列出的 P0。

## 3. 实现和资源所有权

- `internal/stream/sink.go` 的 Emit 仍是唯一正文写者。TryLock 拒绝并发 Emit。Start、空 delta 和提前 Usage 不提交。第一个非空正文或合法 Finish 才可提交 SSE，WriteHeader 前原子置位，部分写、短写及 Flush 失败都保持已提交。Fault 封闭输入，仍可写时只试一次脱敏错误事件。End 必须由外层确认持久化后显式传入，Close、取消和 EOF 均不合成成功。
- `sink.go` 的 watchCancel 在首次需要缓冲或交付时为可取消请求注册一次 context.AfterFunc。无单独生产者、后台写协程、聚合队列或逐事件回调。取消时只在活动 I/O 期间推进该响应的写期限，回调不写 Header、正文或 Flush。释放 ioMu 后才等待 Sink 锁。终态在 unlock 统一清理数组、终止信用和回调。停止回调成功由持锁方关闭 drained，否则回调退出时关闭。Close 在解锁后等待该信号。没有向此通道发送数据。正常 End 不撤销上游执行，尝试 Context 的创建方仍须负责正常 cancel。
- `internal/stream/http.go` 首次提交前沿 Unwrap 检查 FlushError 或 Flusher 和写期限能力，缺失返回 http.ErrNotSupported。逐帧截止取当前时间加默认 5 s 与请求期限的较早值，写、刷新及刷新后的检查共用该期限，成功非终止帧清除期限。控制器与真实传输须能在阻塞 I/O 期间安全调整局部期限。仅实现 Flusher 的接口无法转交底层 Flush 错误，包装器优先使用 Unwrap 或 FlushError。
- `internal/access/tcp/server.go` 给 H2 增加连接写进展保护。只有整连接无法写入才触发该保护。单流取消和窗口不足仍由对应流处理。5 s 为零进展期限，有字节写出会重新计算。真实 TLS 关闭还可增加等待时间。此改动不会给正常长流加固定 5 s 生命周期。
- `internal/stream/buffer.go` 保留 Used() 表示活跃数组容量，新增 Charged() 表示硬准入计数，含未分配的终止额度。两者独立采样，不用相减结果做并发准入。原子 CAS 在分配前申请，JSON 扩容同时计旧、新数组。每个 SSE 帧申请 max(编码长度,169) 减去已有信用，发送完移除数组引用并保留 169 B 信用，下一帧可直接替代这份额度。169 B 由脱敏模板及规范 UUID 计算，覆盖 14 B DONE。无先全退再抢占的间隙。未提交拒绝、终结、取消、写错和放弃均归还。帧间没有常驻输出数组。
- `internal/stream/wire.go` 保持 64 KiB 常规水位参考，单帧编码总量硬限 256 KiB，无每流最大预分配。每流同步最多一个在途 SSE 帧。JSON 默认上限 1 MiB，在 Finish 和后续用量更新时就检查、预留最终尾部容量，End 才一次写入。实例 Budget 必须由所有请求共享。入站槽仍由 G04 控制，默认 32 活跃、32 等待。预算不覆盖 G06 输入、TLS、协议缓存、运行时和 GC，不能作为 RSS 上限。
- `internal/ports/resume.go` 的 ReadStream 在取消与 Next 返回同时发生时，对已含对应 ctx 错误的 Failure 原样返回，否则用 errors.Join 保留两个原因。其他取消路径不变。不继续消费，不恢复，不补发。ReadStream 的 OnceValue 和 G06 的 Once 负责关闭上游。G07 无权关闭底层共享连接。

## 4. 失败复现和修复证据

以下为本轮实际执行，Go 命令使用 GOPROXY=off。无修改前负例的项目沿用原有测试。

| 阶段 | 命令及退出码 | 实际观察 |
|---|---|---|
| 起始 | `go test -race -count=1 ./internal/stream/...` 0 | 原有用例通过 |
| 首个失败 | `go test -race -count=1 -run '^Test(V20TerminalUnderPressure\|NoFlushBeforeCommit)$' ./internal/stream/...` 1 | 两种终点均 ErrBudget，各 0 个终止事件。缺 Flush 的 Writer 已提交并写入一次 |
| 整连接黑洞 | `go test -count=1 -timeout=15s -run '^TestV21HTTP2ConnectionStall$' ./internal/stream/...` 1 | 初版到虚拟第 8 秒仍持有 131273 B。加连接超时后，原 8 秒整体验证在 1.27 和 1.26 分别失败 5/5、3/3。追查到 TLS close_notify 自身也有 5 s 期限，改为独立观测底层写超时和 Handler 排空，保留流级 1 s 期限，断言首次网络写超时不晚于第 5 秒 |
| 取消回收 | `go test -race -count=1 -run '^TestCancel(BlockedIO\|IdleAndDrain\|lationAndEnd)$' ./internal/stream/...` 1 | 阻塞写等待完整 5 s，128 个空闲 Sink 取消后仍有 11904 B 数组、22720 B 总占用，取消回调 0 次 |
| JSON 最终容量 | `go test -race -count=1 -run '^TestJSONCapacityBeforeEnd$' ./internal/stream/...` 1 | 缺 1 字节时 Finish 或尾部 Usage 仍返回 nil，剩余占用 214 或 281 B |
| 跨卡复现 | `go test -race -count=1 ./testdata/stream` 1 | 初始替身只见取消，Failure 和 End 均未交给消费者。核对新 G06 后将同一交错升级为真实回环，分别检查源端完成和下游投递，禁止把 End 交给取消的消费者 |
| 跨卡复核 | `go test -race -v -count=1 ./testdata/stream` 1 | G02 修复前 failure、joined 均丢失类型，end 已有一次可信完成、零次下游 End。G02 修复后三种均通过 |
| 静态检查 | `go vet ./internal/stream/...` 先 1 后 0 | 新测试中的 cancel 只在并发分支调用，vet 无法确认覆盖全部路径。补显式取消并拆出首帧前取消用例 |

## 5. 正式场景与最终回归

| 用例 | 测试与范围 | 命令与退出码 | 证据 | 结果 |
|---|---|---|---|---|
| V19 | sink_test.go 的 TestV19RoleThenFault，wire_test.go 的空文本与提前用量 | `go test -race -count=3 ./internal/stream/...` 0 | 3/3，模拟规范化 Start 后失败，零提交、零写、零刷新，调用方仍可映射 502 或 422 | PASS |
| V20 | TestV20OneErrorNoDone、TestV20ReadStreamEOF、terminal_test.go 的 TestV20TerminalUnderPressure | 同上，0 | 3/3。普通中断、Finish 后 EOF、4 KiB 共享预算耗尽时的 Fault 和正文拒绝均只交付一个 error、零 DONE、一次写头。已授权 End 在同等压力下仅一次 DONE。兄弟流额度不受损，最终两项计数均为 0 | PASS |
| V21 | limits_test.go、terminal_test.go、http_test.go、stall_test.go | 同上，0 | 3/3。原始与转义后的 256 KiB 边界均受控。真实 TLS h2 单流 16 KiB 窗口、128 KiB 写入、250 ms 超时及主动断流两条路径，兄弟请求在同一连接完成。G04 TLS h2 + net.Pipe 整连接停读时三轮均为虚拟 5 s 首次写超时、10 s Handler 退出，唯一连接槽恢复，额度归零 | PASS |

- 上述 G07 场景不连接账本或真实供应商，物理模型调用、账本请求、尝试数、冻结及实扣均为 0。V19 的角色使用规范事件模拟。V21 整连接测试使用真实 Go TLS/H2 协议实现和受控字节管道，单流测试使用本机 TCP。TestHTTP1CancelAfterFirst 验证受信 TLS H1.1 首帧后断开。
- `cancel_test.go` 用 net.Pipe 阻塞 Write 与 Flush，主动取消后均无需推进虚拟时间即可解除。TestCancelIdleAndDrain 每次 64 个 SSE、64 个 JSON，同步等待排空，128 次尝试取消，重复 Close 后计数不变、Used 与 Charged 均为 0。TestCancellationAndEnd 每次 32 轮、两个取消者，等待全部退出，最多一个 DONE。TestTerminalFlushFailure 验证失败终点不补写。无基于瞬时协程总数的判断。
- `testdata/stream/evidence_test.go` 是独立跨卡回环测试。每轮 failure、joined、end 各 1 次模拟 POST、一次读取器关闭、零次下游 End，无重发，无 PG 或付费调用。三个样本均保留请求号与用量。可信 End 通过原流 Receipt 确认。该目录需显式纳入命令，默认 G07 套件另含 TestReadDeadlinePreservesFailure。

| 最终命令 | 退出码与结果 |
|---|---|
| `go vet ./internal/stream/...` 及 `go vet ./internal/ports/... ./internal/access/tcp ./testdata/stream` | 各 0 |
| `go test -race -count=3 ./internal/stream/...` | 0，2.592 s |
| `go test -race -count=3 -timeout=90s ./testdata/stream ./internal/access/... ./internal/auth/... ./internal/identity/... ./internal/domain ./internal/ports/... ./internal/provider/...` | 0，11 个包通过 |
| `GOTOOLCHAIN=go1.26.0 go test -race -count=3 -timeout=90s ./internal/stream/... ./testdata/stream ./internal/access/tcp ./internal/ports/...` | 0，5 个包通过 |
| `go test -race -count=10 -timeout=75s ./internal/stream/... ./testdata/stream` | 0，两个包各 10 轮均通过，5.117 s 与 1.552 s |
| `go test -race -count=3 -v -timeout=60s ./internal/stream/... ./testdata/stream` | 0，33 + 1 个顶层用例，102 次通过，零跳过 |
| `python3 tools/plan.py check`、`python3 tools/plan.py status` | 各 0，20 卡、57 场景、2 人工项，G08 尚未解锁 |
| `git diff --check`、`git status --short`、变更 Go 文件的 `gofmt -l` | 各 0，无格式差异。工作树保留并行改动和未跟踪文件，普通 diff 不含未跟踪文件 |

收尾时再次执行 `go vet ./internal/stream/...`、`go test -race -count=3 ./internal/stream/...` 及 `go test -race -count=3 ./testdata/stream`，均退出 0。对 internal/stream、testdata/stream 和本报告下共 14 个未跟踪文件逐一执行 `git diff --no-index --check /dev/null <文件>`。各文件与空文件有差异，退出 1 且无空白错误输出，检查脚本退出 0。

## 6. Benchmark

新增 `internal/stream/bench_test.go`。修改 G07 生产代码前和完成后均执行 `go test -run '^$' -bench '^BenchmarkSSE$' -benchmem -benchtime=250ms -cpu=1 -count=3 ./internal/stream/...`，各退出 0。以下为三轮中位数，单协程、无 race、固定输入、丢弃式 Writer，仅测首帧之后的 Emit、计量、编码、期限检查和空刷新。不含首帧、HTTP 系统调用、TLS、真实上游、取消注册或 GC 尾延迟。与上节真实测试分开执行。

| 输入 | ns/op 修前 → 修后 | B/op 修前 → 修后 | allocs/op 修前 → 修后 |
|---|---:|---:|---:|
| 16 B | 393.1 → 409.4 | 288 → 224 | 3 → 1 |
| 256 B | 725.5 → 586.0 | 544 → 480 | 3 → 1 |
| 4 KiB | 5620 → 3252 | 4928 → 4864 | 3 → 1 |
| 64 KiB | 82933 → 44756 | 73792 → 73728 | 3 → 1 |
| 256 B 高转义 | 4638 → 2623 | 1088 → 1024 | 3 → 1 |

每帧少两个临时对象、64 B。16 B 样本慢约 4.1%，不能推断所有负载均加速。没有启用大对象池、异步队列、动态聚合、优先级调度或 unsafe。没有用微基准推断生产容量。

## 7. 联合回归、风险和回退

- 本次 G07 交付范围内没有未解决的已知 P0/P1。受测阻塞、终结、取消和资源争用均排空，没有观察到新的竞态或确定性泄漏。尚未测长时间高并发 RSS、GC、真实断网、代理缓冲或生产取消分位数。第三方 Writer 若声称支持期限却无法中断 I/O，仍可能阻塞，不能用后台写者掩盖。连接有零星进展时 5 s 零进展计时会更新。
- G08 应保留具体 Sink 并立即 defer Close，所有入口共享一个 Budget，Config.Cancel 仅绑定尝试，成功时另由创建方释放 Context。唯一执行循环保留原 G06 ReceiptStream，分别检查 Receipt、读取错误、Committed 和本地交付结果。先确认持久化再交付 End。提交前错误由调用方显式映射，提交后不可重写。未知费用保留 PENDING。其他供应商将来需提供等价完成证据。G07 本轮不更改统一端口。
- G13 使用固定版本 LQUIC 后实测单流期限设置、提前到期、清除、FlushError、取消、同连接兄弟流及连接级阻塞。未拉取或修改外部 LQUIC，未运行 UDP/H3、PG 集成、G08 端到端、真实供应商、付费请求、生产压测或远程 CI。本次结论仅为联合回归准备情况。
- 触发回退的信号包括重复交付、终点异常、额度长期不归零、暂停读取时连接槽无法回收、取消丢失 Failure 或兄弟流失败。停止相关准入并限时排空，记录匿名计数。按本次补丁反向撤销 G07 实现及新增测试，单独撤销 G04 WriteByteTimeout 和 G02 错误保留分支。核对修复前文件摘要，保留原未提交实现、DisableGeneralOptionsHandler 与其他并行修订。不得对整个工作树 reset 或 clean。无数据库迁移，未产生真实账目。接线后若回退，按请求、尝试、供应商证据与分录核对，禁止重放或按时间解冻。
