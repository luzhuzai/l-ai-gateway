# G07 · SSE 与背压第二轮专项证据核查

2026-12-19 · M1 · 独立复核 · 仅新增本报告

**历史材料已补齐至 G07 模块级。** 找到原始专项 Review 全文，核实原结论为 **BLOCK**，已确认的缺陷为 3 个 P1、1 个 P2，无 P0。找回修前 8 个 Go 文件的逐文件校验依据和当时的基准原始输出。附录 A 保存原文，附录 B 提供修前文件的可复核差异，附录 C 说明运行时跟踪的复跑方法。

**当前行为在受测范围内通过。** 原 4 项均有当前代码和独立回归证据。V19、V20、V21 通过，未确认新增 G07 缺陷，未分配新的 R2-G07 编号。联合 JR-10 仍为部分闭环。建议负责人复核后解除 G07 因缺失专项原文产生的 NEED_EVIDENCE。本报告不变更验收状态。

**G08 保持 NO_GO。** [独立联合回归](G05-G07-regression.md) 第八、十二章的资金反例、其他卡证据和流程条件须单独复核。期间看见 G05 第二轮变更，本轮没有对其做实库复验，无权判定 RG-01、RG-02 在新版本上的状态。没有执行 accept，没有修改 progress，没有启动 G08。

## 1. 历史证据完整性

### 1.1 证据来源和恢复方法

1. 仓库没有 `reviews/`。检查当前分支、未跟踪文件、工作树、stash、全部本地引用和 reflog。对 `*G07*`、`reviews/**`、`internal/stream/**`、`testdata/stream/**` 的路径历史仅找到任务卡。按 `-SG07-P1-001` 查无记录。没有把 [开发报告](G07.md)、[修复报告](G07-fix.md) 或联合回归 §2.2 的转录代替原文。
2. 从同项目 Codex 会话 `01a288ff-373b-7a12-800c-8005c131339e` 的已完成回合 `01a28c3d-0416-7f41-8748-36df7b3255bb` 恢复最终消息 `msg_045ee876de48855b016b25f5213cf087d0815c887adbb5c21f`。结束时间为北京时间 2026-12-19 11:13:59。先读取会话历史，再按回合单独读取带输出记录，两次最终正文完全相同。全文含 13 章和最终结论，1,389 行、57,692 字节，UTF-8、LF、末尾无换行，SHA-256 为 `ecb34f8ad3397c86b34f413a292138a8197d1fdb5c719497f4e533a62f96519a`。原文中的位置、结构大小和判断均指修前状态。
3. 从该回合命令 `exec-8ada5edf-6b6c-4270-98aa-da6eb4411d09`、`exec-ba934c49-c2c7-44f6-b961-b835028f391c` 的 `nl -ba` 输出按连续行号和下一个文件名边界提取四个实现、http_test.go 和 limits_test.go。历史工具返回有截断，仅采用完整文件段。修复回合 `01a28c92-077f-7671-a4ed-db76bd159b6d` 的前置命令 `exec-0118438a-c514-49cf-8397-d36aad708e9c` 在修改前对八文件逐一做了 `shasum -a 256`。上述六份重建内容逐字节摘要吻合。sink_test.go 和 wire_test.go 用当前内容与历史全长摘要匹配，未用缺失片段猜测旧内容。
4. 八文件中四个实现和 http_test.go 有变化，其余三个测试完全相同。http_test.go 保留原流控用例，抽出共享测试函数，增加主动断流、读满 1 KiB 后的同步检查、Charged 断言和 H1.1 用例。另有四个新文件 bench_test.go、cancel_test.go、stall_test.go、terminal_test.go。跨卡探针另在 testdata/stream。未发现删除原有用例或放宽其断言。**仅据 Git HEAD 仍不能重建当时的整个未提交仓库**，本轮没有在磁盘上恢复、编译或运行旧树。
5. 独立核对[联合审查原文第 5 节](/Users/Admin/.codex/visualizations/2026/12/19/01a28c53-b4da-7e80-a6ca-ed69497d9e3d/G05-G07-joint-review.md) 的 JR-02、JR-03、JR-10。原专项第二章四个编号与联合回归 §2.2 一一对应，没有漏录或降级。原专项第十章检查场景、第十一章待验证风险与第十二章放行条件另列，不把风险表或联合编号重复计入四个缺陷。

### 1.2 工作树及适用版本

- `main`，HEAD `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6`，当前分支 8 条提交，最新 G05。只有一个工作树，无暂存差异、未合并索引或 stash。开始时 29 个跟踪文件有修改，未跟踪文件展开后 49 个，含 internal/stream 的 12 个 Go 文件、testdata/stream 的探针以及 G07 历史报告。G02 已验收，G08 仍等待 G03–G07。
- 开始时含联合回归报告的源树 SHA-256 为 `69840fb36b3ad6ae5946533b7fa1704dd4885f0e6270b21e3dce26433274c23e`。按该报告 §1.2 的清单排除报告自身，复算得 `078edccdfad9e519d3be2cf699b896b38dc68be23236f2a44ea86693dd94aaa8`，与上轮受测树吻合。核查过程中其他工作更新了 store、账本测试及报告，不能再用起始摘要代表整个目录。
- 以附录 B 的文件清单锁定 G07。本轮读完 AGENTS、任务卡、路由与 API、三份仓内报告、专项全文、全部 4 个实现和 8 个测试或基准文件、跨卡探针，核对验收表第 20–22 行、OpenAPI 的提交与中断约定、ledger 的执行/计费状态以及相关 G02/G04/G06 代码。下列两条只读命令在本轮分别得到 `466fbfb76110a64632aecdd97069e995f202bcb9f17df36306c046eaff05cb53` 和 `fa5c3be5bc2741a2f2737b78a955c8a5f83b3dd934bcc56348255e04d3d04623`，后者覆盖 57 个文件。

```bash
git ls-files --cached --others --exclude-standard -z -- internal/stream testdata/stream | xargs -0 shasum -a 256 | shasum -a 256
git ls-files --cached --others --exclude-standard -z -- internal/stream testdata/stream internal/ports internal/provider internal/domain internal/identity internal/access/tcp internal/testclock go.mod go.sum | xargs -0 shasum -a 256 | shasum -a 256
```

## 2. 原始缺陷逐项独立核对

下表中的 stream 指 internal/stream。原专项中的三个 P1 都曾阻塞 G08。VERIFIED_FIXED 仅用于明确复现条件与当前验证边界。

|原始 ID、等级|修前问题与触发条件|当前修复位置|本轮回归证据|判断及剩余风险|
|---|---|---|---|---|
|G07-P1-001 · P1|H2 整连接停读，DATA 占住连接写者，单流超时排队的 RST 也发不出，Handler、槽和额度不能按时回收|[tcp.New](../internal/access/tcp/server.go#L42) 加 5 s 无写进展保护。[Sink.write](../internal/stream/http.go#L73) 仍设逐帧期限，[watchCancel](../internal/stream/sink.go#L111) 只提前局部期限|TestV21HTTP2ConnectionStall、TestV21HTTP2FlowControl、TestHTTP2CancelOneStream 及 §4 跟踪|**VERIFIED_FIXED**，整连接零进展受限。零星字节进展会延长连接保护，TLS 关闭有额外等待|
|G07-P1-002 · P1|A 首帧后退款，B 占尽额度并阻塞，仍可写的 A 无法再申请错误或成功终点|[buffer.drop/grow](../internal/stream/buffer.go#L56)、[terminalBytes](../internal/stream/wire.go#L114)、[frame](../internal/stream/wire.go#L157)、[interrupt](../internal/stream/sink.go#L235)。首帧申请覆盖终止帧，帧间连续保留 169 B 准入额度|TestV20TerminalUnderPressure 的 fault、end、rejected delta，TestTerminalFlushFailure|**VERIFIED_FIXED**。额度确保可编码，无法保证失效连接一定收帧。169 B 取决于现行模板和 36 字节 UUID|
|G07-P1-003 · P1|Next 返回 Failure 或已验证 End 时恰好取消，旧 ReadStream 直接返回 ctx.Err 丢失证据|[ReadStream](../internal/ports/resume.go#L49) 保留类型化错误及取消原因。[ReceiptStream](../internal/provider/openai/receipt.go#L13) 在原流保留完成、用量及来源|TestReadDeadlinePreservesFailure、TestJR02EvidenceAtCancellation、TestReceiptAtCancellationBoundary、TestReceiptSurvivesReadStream|**VERIFIED_FIXED**，限当前 G02 + OpenAI G06。普通 ports.Stream 没有 Receipt 能力，调用方必须保留原流。与 JR-02 重合|
|G07-P2-001 · P2|经编码回调造成两份 wire 逃逸，普通文本反复执行转义扫描|[wire.content](../internal/stream/wire.go#L36)、[frame](../internal/stream/wire.go#L157) 直接测量与输出，普通文本用已测结果，数字写入目标，创建时间在 [New](../internal/stream/sink.go#L70) 固定|BenchmarkSSE 五组输入，TestSSEFlushAndDeadlines、TestV21EscapedWireAccounting|**VERIFIED_FIXED**，历史 3 次、本轮 1 次分配。需转义时仍有两遍处理，小帧耗时未全面改善|

**联合 JR-10 · P3 · PARTIALLY_FIXED。** [ports.Sink](../internal/ports/ports.go#L44) 仍只暴露 Emit 和 Committed。具体 [Close](../internal/stream/sink.go#L98) 可重复调用并等待回调，TestAbandonBufferedOutput 与 TestCancelIdleAndDrain 通过。若持有未撤销的上下文，只留接口且放弃未结束的 JSON，数组或额度仍可能无主动清理路径。后续装配必须在构造成功时保留并登记具体关闭函数。此项不属于原专项四项，也不在本轮接线。

## 3. 当前行为正确性与测试证据

### V19 · 首次提交前异常 · PASS

- [TestV19RoleThenFault](../internal/stream/sink_test.go#L94) 用规范化 Start 表示仅 role。Fault 返回 UpstreamFailure，工具能力错误返回 UnsupportedCapability。两者都取消当前尝试，Committed 为 false。Header、WriteHeader、Write、Flush、写期限均无副作用。调用方可各写一次 502 或 422，之后的正文被拒绝。
- [TestSSEFlushAndDeadlines](../internal/stream/wire_test.go#L49)、TestEmptyCompletionAndEarlyUsage、TestCancelBeforeFirst 验证空 delta、单独用量、正文前取消均不提交。合法无正文 Finish 可以提交。TestNoDeadlineSupport 和 TestNoFlushBeforeCommit 验证缺失能力仍可走 HTTP 错误路径。
- G06 TestV16SnapshotsWaitForDone 单独验证角色不算正文。原联合回归第七章 12、§9.2 的 role-fault 是当时真实适配器到 502 的隔离探针。本轮没有重新运行该临时探针，当前 V19 是 Sink 及调用方可映射性的直接证据，未验证正式服务完整错误 JSON。

### V20 · 首次提交后异常 · PASS

- [Sink.write](../internal/stream/http.go#L108) 在 WriteHeader 前设置 committed。TestV20OneErrorNoDone 在头写入回调内读到 true。正文后故障共 1 次写头、2 次写和刷新，1 个脱敏 error、0 个 DONE。Fault、Finish、End 和正文均不能继续。TestV20ReadStreamEOF 在 Finish 后遇裸 EOF，读取器关闭，由同一调用者显式交付 Fault，共 3 次刷新，未将 EOF 提升为成功。
- [TestWriteFailureIsTerminal](../internal/stream/sink_test.go#L181) 覆盖首次写零字节、3 字节短写、3 字节并返回错误、对端提前关闭、Flush 失败。每条路径均只允许一次写头和一次写，写失败不再刷新，Flush 失败也不重试。Committed 不回退，尝试已取消，活跃容量归零。TestJSONPartialWrite 验证非流式同样不二次交付。
- [TestV20TerminalUnderPressure](../internal/stream/terminal_test.go#L20) 对共享 4,096 B 额度设屏障，B 持有 A 预留之外的全部字节。A 的 Fault 或下一正文被拒时均只有一次 error 和零 DONE，显式 End 的对照只有一次 DONE。三条分支中 A 都仅一次写头，不侵占 B 的配额，B 解除后 Used、Charged 均为零。
- [TestTerminalFlushFailure](../internal/stream/terminal_test.go#L158) 验证 End 或 Fault 的末次写入成功但 Flush 报错，随后不补写，额度归零。**已写入的 DONE 仍可能抵达客户端**。这与上游中断时不得创造成功终点是不同的时序。TestProtocolFailure 拒绝非法顺序、无效 UTF-8、非法用量和跨模型拼接。

### V21 · 背压、取消与资源释放 · PASS

|边界|本轮测试与实测约束|
|---|---|
|慢写和单写者|[TestV21SlowWriter](../internal/stream/limits_test.go#L17) 在阻塞写期间持有额度，第二写者被 ErrConcurrent 拒绝，另一流仍能交付。虚拟 5 s 后原写者返回 os.ErrDeadlineExceeded，尝试取消，无补写。TestCancelOrTimeoutBeforeFlush 检查缓冲写成功后发生取消或到期时零后续 Flush|
|单事件字节上限|TestV21FrameLimit、TestV21ExactWireLimit、TestV21EscapedWireAccounting 覆盖原始过长、转义膨胀、含元数据的精确 262,144 B 及多 1 B。边界可交付，超限在提交前拒绝或已提交后只发一次 error。64 KiB 是规划水位，不是额外硬限|
|全局额度|TestConcurrentBudget 的 12 个竞争者仅 2 个获准、10 个拒绝，解除屏障收齐全部结果。TestSharedBudget 验证 JSON 与 SSE 共享额度及扩容新旧数组同时计费。Used 是活跃数组容量，Charged 包括空闲终止额度，不能仅用前者判断完全归还|
|非流式上限|TestBufferedResponseLimit、TestJSONOnce、TestJSONCapacityBeforeEnd 在 Finish 或尾部用量时预检已知尾部。少 1 B 时提交前失败并归还额度，精确容量在 End 时一次写出。默认总上限 1 MiB|
|取消传播|[TestCancelBlockedIO](../internal/stream/cancel_test.go#L42) 用 net.Pipe 分别阻塞 Write 与 Flush。主动取消后无需推进虚拟时钟，写协程退出、一次撤销、Charged 归零。TestHTTP1CancelAfterFirst 使用真实 H1.1 TLS 回环验证正文后关闭|
|排空和终结竞争|TestCancelIdleAndDrain 每轮同时取消 64 SSE 和 64 JSON，回调完成后正好 128 次撤销，两种额度为零，重复 Close 不再释放。TestCancellationAndEnd 每轮 32 次交错、各两个取消者，等待退出后至多一个 DONE、一次写头、至多一次撤销，Charged 为零|

**生命周期。** [ReadStream](../internal/ports/resume.go#L32) 等同步消费返回才再次读取。Sink 没有事件队列或后台写者。[watchCancel](../internal/stream/sink.go#L111) 按请求在首次需要输出或缓存时注册，活动写期间只调整本响应期限。释放 ioMu 后再等待流锁，避免逆序等待。[unlock](../internal/stream/sink.go#L131) 对已封闭流移除数组和额度，停止未启动回调或等待已启动回调自行关闭 drained。Close 在解锁后等待。成功 End 不替创建者释放尝试上下文。重复关闭及抢占写在实测中未出现第二次响应或额度下溢。

## 4. 真实 HTTP/2 多流与阻塞退出

[http_test.go:19–141](../internal/stream/http_test.go#L19) 用本机 TCP、证书校验、ALPN h2、HTTP/2 及同一个 Transport。服务端回传 RemoteAddr，两个快请求分别检查与慢请求相同的对端及 DONE 尾帧。单流接收窗口 16 KiB，慢流写 128 KiB，客户端先读 1 KiB，已越过小首帧，再停止读。主动取消分支还确认第一条快流已完成且慢写尚未返回，再关闭慢响应体。两分支均检查慢写报错、尝试取消、已提交，第二条快流成功，Used 和 Charged 都为零。

**独立时间证据。** 为核对原审查 §10.2 提到的重叠和超时原因，分别对两个用例做三轮 race 运行时跟踪。表中是相对每轮首个 H2 runHandler 创建时刻的毫秒数。快流列是 Handler 创建至退出的区间。按测试发起顺序逐轮配对，未用墙钟 sleep。

|用例 / 轮次|第一快流|流级超时回调启动|慢 Handler 退出|第二快流|
|---|---:|---:|---:|---:|
|停读 1|0.977–1.232|250.715|250.967|251.143–251.499|
|停读 2|0.887–1.173|252.195|252.392|252.538–252.971|
|停读 3|0.901–1.124|251.038|251.137|251.296–251.591|
|主动取消 1|1.731–2.212|未触发|2.406|2.526–2.835|
|主动取消 2|0.899–1.167|未触发|1.316|1.399–1.639|
|主动取消 3|1.211–1.476|未触发|1.608|1.685–1.918|

每轮第一快流在慢流存活期间完整执行，第二快流在慢流退出后才启动。停读分支配置 250 ms，3/3 出现 onWriteTimeout。取消分支配置 10 s，测试上下文为 6 s，3/3 均未触发该超时回调。两组分别观察到 9/9 个 Handler、71/71 和 68/68 个异步帧写者退出。真实流控测试自身只断言错误非空，跟踪证明了回调时序，未提取返回错误的具体类型。数值含 TLS、调度、race 和采集开销，不能当成生产取消延迟。

**整连接停读是另一类故障。** [TestV21HTTP2ConnectionStall](../internal/stream/stall_test.go#L79) 使用 G04 tcp.New、真实 TLS/H2 和受控 net.Pipe，避免内核缓冲继续吸收数据。单流期限 1 s，整连接无进展保护 5 s。三轮日志均为虚拟第 5 s 底层写超时、第 10 s Handler 排空。唯一连接槽恢复，两个额度计数为零，Serve 返回。TLS 关闭可能另需 5 s。测试分开限制底层超时及后续 6 s 等待，**没有满足 8 s 总退出的证据**。整连接不可写时传输层可以回收连接，正常单流取消不触发该路径。

**协程核查。** 另一次组合跟踪覆盖上述三种 H2 场景与两个取消场景，每个三轮。按 GoID 匹配 NotExist → 可运行和最终 → NotExist，统计实际启动并退出的协程。

|入口函数|启动|已退出|
|---|---:|---:|
|Sink.watchCancel.func1|399|399|
|TestCancelBlockedIO 写者|6|6|
|TestV21HTTP2ConnectionStall 服务协程|3|3|
|serverConn.runHandler|21|21|
|serverConn.writeFrameAsync|162|162|
|serverConn.readFrames / ClientConn.readLoop|9 / 9|9 / 9|
|clientStream.doRequest|21|21|
|stream.onWriteTimeout-fm|6|6|

没有把单次协程总数当作泄漏判断。跟踪结束时还可见运行时 GC 和跟踪自身的服务协程，未纳入业务退出数字。调度会改变异步帧写者和回调数量，应核对同次运行的创建、最终退出和额度，不要求再次获得固定数量。

## 5. 跨模块语义

- **取消只停止交付和尝试。** G07 的 Budget 只记输出容量。四个实现没有调用 Ledger、定价、退款、重发或切换逻辑。Config.Cancel 的注入对象应是本次尝试，不能关闭下游共享连接或取消账务清理。Fault 交付成功时 Emit 可能返回 nil，仅表示错误事件写入成功。
- [TestJR02EvidenceAtCancellation](../testdata/stream/evidence_test.go#L54) 在原流 Next 已返回、ReadStream 检查取消之前设置确定性交错。failure、joined、end 三种场景各轮均为回环模拟上游 1 次接收、读取器关闭 1 次、消费端 End 0 次、无 DONE、Charged 归零。三者均保留供应商关联号与总量 2。两种失败都能用 errors.Is 识别取消、errors.As 取得 Executed 的 Failure。完成分支源端观察到一次 End，原 Receipt 仍为 Complete 且 UsageFinal。TestReadDeadlinePreservesFailure 还覆盖期限与类型化失败同返。
- **写错不证明免费。** G06 TestReceiptSurvivesReadStream 的 sink-error 验证消费端短写保留上游回执。TestReceiptAtCancellationBoundary 验证先完成后取消不丢失完成事实，取消先到不能推导成功。[ClassifyBilling](../internal/domain/decision.go#L43) 需要 NotExecuted 与 NoCharge 同时成立才能分类为 RELEASED。未知费用保持 PENDING。TestBillingEvidence、TestSuccessWithoutUsage、TestCanFallback 对缺证、成功缺量、取消或提交后禁止切换给出独立证据。实际账务仍需 G05 验证证据来源与状态。
- 原联合回归第七章 12–21 和 §9.2 的 PG 隔离探针记录了仅 role 异常仍待核、断流保留冻结、已结算的末次 Flush 错误补记交付失败而保留实扣。这些是历史证据。本轮未启动 PG 或重跑临时 RGLink/RGWire，未把账本历史结果升级为当前集成结论。G07 不可自行判断持久化是否成功，成功终点必须由持有证据的一方在确认后显式交给 Sink。JR-03 的持久化归属也没有转移给 G07。

## 6. 执行记录与性能旁证

环境为 Apple M2、darwin/arm64、Go 1.27.3、CGO_ENABLED=1。Go 命令使用本机依赖和 GOPROXY=off。只使用合成数据、受信 TLS 本机回环、标准库协议栈和可控管道。

|命令或检查|退出码|本轮结果|
|---|---:|---|
|`git status --short`、`git status --short --untracked-files=all`、`git branch --show-current`、`git rev-parse HEAD`、`git log --oneline -15`、`git worktree list`|各 0|基线及并行变更见 §1|
|`python3 tools/plan.py check`、`python3 tools/plan.py status`|各 0|20 张卡、57 个场景、2 项人工验收，只有 G01/G02 已验收|
|`go test -race -count=3 ./internal/stream/...`|0|2.393 s|
|`go test -race -count=3 ./testdata/stream ./internal/ports/... ./internal/provider/openai ./internal/domain ./internal/access/tcp`|0|6 个包通过，显式指定默认通配符不包含的 testdata 探针|
|`go test -race -count=3 -json -timeout=60s ./internal/stream/... ./testdata/stream`|0|逐事件统计脚本退出 0。stream 33 × 3 顶层通过、24 次子用例通过，跨卡 1 × 3 顶层、9 次子用例通过。零跳过、零失败，无 race 报告|
|`GOTOOLCHAIN=go1.26.0 go test -race -count=3 -timeout=90s ./internal/stream/... ./testdata/stream`|0|2.329 s、1.681 s|
|`go vet ./internal/stream/... ./testdata/stream`|0|无诊断|
|附录 C 组合和单独跟踪|各 0|组合 15 次、单项各 3 次顶层通过。整理复跑命令后再执行一次，组合 21/21 Handler、164/164 异步写者、398/398 回调退出，单项六轮快慢时序均成立|
|`go test -run '^$' -bench '^BenchmarkSSE$' -benchmem -benchtime=250ms -cpu=1 -count=3 ./internal/stream/...`|0|15 个测量值，5.062 s。单独性能命令不计入功能测试|
|`git apply -R --check --unidiff-zero -`|0|仅检查附录 B 历史差异能否对当前文件反向匹配，未应用|
|`git diff --check`、`git status --short`|各 0|跟踪差异无空白错误。未跟踪报告另用 `git diff --no-index --check /dev/null reports/G07-evidence-r2.md`，与空文件有差异返回 1，无空白诊断|

报告落盘后，从附录 A 重新提取原文并核对 SHA-256，再对附录 B 的 19 个当前文件逐一核对。用内存中的行列表按差异反向还原五个变动文件，连同三个未变文件，修前 8/8 的 SHA-256 均匹配。校验脚本退出 0，以上操作未回写源码。

采集排障记录。第一次使用 /dev/stderr 管道采集时，测试程序无法打开跟踪输出，解析失败，命令退出 1，该轮不计入结果。改用传递的双向 socket 文件描述符后成功。恢复基准源码时初次手工拆解 shell 引号造成 stdin 格式解析报错，已用 shlex.split 只读拆解记录并重新核对原始文本。未执行历史写入命令，未格式化工作树文件。

**性能旁证。** 修复回合 `exec-405a3165-1680-4899-b711-89722e15e825` 记录了原先四个实现仍在时的同名 Benchmark、退出 0 和 15 行原始测量值。对当时基准源码仅在内存经 gofmt 标准输入规范化，SHA-256 与当前 bench_test.go 一致。下表为各三轮中位数。修前列取历史原始输出，本轮仅执行当前实现。

|输入|历史 ns/op|本轮 ns/op|历史 → 本轮 B/op|历史 → 本轮 allocs/op|
|---|---:|---:|---:|---:|
|16 B|393.1|406.7|288 → 224|3 → 1|
|256 B|725.5|583.7|544 → 480|3 → 1|
|4 KiB|5620|3238|4928 → 4864|3 → 1|
|64 KiB|82933|44592|73792 → 73728|3 → 1|
|高转义 256 B|4638|2599|1088 → 1024|3 → 1|

仅比较热路径单协程、非 race、丢弃式 Writer、首帧之后的样本。16 B 本轮耗时比历史样本高约 3.5%。不同时间运行，没有重新编译修前版做配对实验，不能据此认定生产吞吐或延迟变化。

## 7. 未验证事项和剩余风险

1. 原专项 §10 的 14 个场景中，首帧前后取消、主动断开、同连接隔离、阻塞、写错、Flush、异常终止、空响应、无用量交付、双取消与正常结束竞争、预算耗尽、批量取消均有本轮模块证据。超大帧已覆盖单次及提交后拒绝，持续超大输入冲击未做。32 轮竞争测试不能保证穷尽调度。全链路供应商停止与账务持久化没有在本轮重新装配。
2. 原专项 §11 的 JSON 已知尾部容量及 128 个空闲流取消已验证。G06 大帧扩容生命周期由 G06 负责，未测组合堆峰值。共享实例 Budget 不覆盖 G06 解码、TLS、内核、GC 和栈，也不替代请求并发槽。生产入口跨租户共享同一个实例预算尚待集成证据。
3. 真实 H2 单流试验使用 httptest 和可解包包装器，整连接试验使用 G04 tcp.New。未复跑 G04 完整认证包装链和账本故障联测。H1.1 已测客户端断开，未做专门的真实慢读期限试验。仅提供 Flusher 的包装器可能丢失底层 Flush 错误，第三方传输仍须验证局部期限和取消行为。已进入协议缓冲的字节在取消后仍可能送达。
4. 未做零星持续写进展、长期高并发、RSS、GC、Budget CAS 争用或定时器开销测量。未运行 H3/LQUIC、外部代理、生产、付费请求或远程 CI。未提交、推送或发布。本轮只交付证据。撤回仅涉及本报告，无业务、契约、迁移或历史报告变更。
5. 在登记验收之前仍需负责人固定包含未跟踪文件的可复现集成版本，分别检查并行 G05、G06 的最新交付。G07 证据补齐不解除 G08 的技术或流程限制。

## 附录 A · 原专项 Review 全文

以下为修前历史消息的原文。原文中的 BLOCK、旧行号与旧限制仅反映当时结论。复核 SHA-256 时取四反引号 Markdown 围栏之间的正文，排除围栏和用于分隔结束围栏的最后一个 LF。

<details>
<summary>展开原始 G07 专项审查全文</summary>

````markdown
# G07 · SSE 流式响应与背压专项 Code Review

**审查结论：BLOCK**

当前 G07 的同步背压、单写者、响应提交保护和输出缓冲区限制设计基本合理，已有回归测试也全部通过。但存在 **3 个 P1 问题和 1 个 P2 问题**。其中两个 P1 涉及正式验收场景 V20、V21，另一个涉及 G08 必须使用的上游事件读取接口。

**当前不建议将 G07 接入 G08 主链路。**

本轮只读审查，未修改业务代码、测试、配置、任务进度或开发报告，未开始 G08，未调用真实付费模型。

---

# 一、审查基线与验证结果

## 1.1 仓库基线

| 项目 | 实际结果 |
|---|---|
| 仓库 | `/Users/Admin/Documents/l-ai-gateway` |
| 分支 | `main` |
| HEAD | `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6` |
| 最新提交 | G05 PostgreSQL 预算账本与精确计价 |
| Go 工具链 | Go 1.27.3，darwin/arm64 |
| 模块声明版本 | Go 1.26.0 |
| CGO_ENABLED | 1 |
| G02 | 已验收 |
| G03–G07 | 计划系统显示可开始，尚未登记验收 |
| G08 | 等待 G03、G04、G05、G06、G07 |

工作树存在既有未提交改动，包括 G03、G04、G05，以及尚未跟踪的 `internal/provider/`、`internal/stream/`、`reports/G06.md`、`reports/G07.md` 等。

因此，本次结论针对**当前工作树中的实际实现**。仅检出上述 HEAD 无法复现本次审查对象。

已阅读指定文档、任务卡、验收清单及 [G07 开发报告](/Users/Admin/Documents/l-ai-gateway/reports/G07.md)，并独立核对实现、测试和 Go 标准库源码。

`testdata/stream/` 当前不存在，G07 使用测试内生成的合成事件。

## 1.2 实际执行的验证

| 命令 | 退出码 | 结果 |
|---|---:|---|
| `git status --short` | 0 | 存在既有工作树改动 |
| `git branch --show-current` | 0 | main |
| `git rev-parse HEAD` | 0 | 4ae2cc8 |
| `git log --oneline -20` | 0 | 当前共 8 条提交记录 |
| `python3 tools/plan.py check` | 0 | 20 张卡、57 个场景、2 项人工验收 |
| `python3 tools/plan.py status` | 0 | G08 尚未解锁 |
| `go vet ./internal/stream/...` | 0 | 通过 |
| `go test -race -count=3 ./internal/stream/...` | 0 | 通过，2.124s |
| `GOPROXY=off GOTOOLCHAIN=go1.26.0 go test -race -count=3 ./internal/stream/...` | 0 | 通过，2.599s |
| `GOPROXY=off go test -race -count=3 -v ./internal/stream/...` | 0 | 20 个顶层测试各通过 3 次 |
| `GOPROXY=off go test -race -count=1 ./internal/domain ./internal/ports/... ./internal/access/common ./internal/access/tcp ./internal/provider/...` | 0 | 8 个相关包通过 |
| `GOPROXY=off go test -count=1 -run '^TestServerWriteByteTimeout$' -v net/http/internal/http2` | 0 | 标准库连接写超时测试通过 |
| `git diff --check` | 0 | 通过 |

另外使用 Go 编译器的 `-gcflags=-S` 和 `-gcflags=-m=2` 独立检查了类型大小及逃逸情况。

没有发现仓库现成的 Go Benchmark。本轮未新增 Benchmark，未执行大规模压力测试，未测量实际 RSS、吞吐量、`allocs/op` 或 `B/op`。

---

# 二、已确认问题列表

| 编号 | 级别 | 问题 | 所属边界 | 阻塞 G08 |
|---|---|---|---|---|
| G07-P1-001 | P1 | HTTP/2 整条连接停止写入时，逐流截止时间无法独立保证写者退出 | G04/G07 | 是 |
| G07-P1-002 | P1 | 全局输出预算耗尽时，已提交且仍可写的流可能无法发送错误终止帧 | G07 | 是 |
| G07-P1-003 | P1 | ReadStream 取消竞争可能丢弃上游返回的执行与费用证据 | G02/G06/G07 调用边界 | 是 |
| G07-P2-001 | P2 | SSE 每事件存在可确认的重复堆分配和编码扫描 | G07 | 否 |

未发现足以认定为 P0 的现有缺陷。

以下问题区分源码可以证明的执行路径和已经运行的复现测试。新增故障注入测试不属于本次只读审查范围。

## G07-P1-001 · HTTP/2 整连接写阻塞可能长期占用写者和输出额度

**级别 P1 · 阻塞 G08**

### 源码位置

- [internal/stream/http.go:49–96](/Users/Admin/Documents/l-ai-gateway/internal/stream/http.go#L49) · `Sink.write`
- [internal/stream/sink.go:87–117](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink.go#L87) · `Sink.Close`、`Sink.Emit`
- [internal/stream/wire.go:123–127](/Users/Admin/Documents/l-ai-gateway/internal/stream/wire.go#L123) · `Sink.frame`
- [internal/access/tcp/server.go:38–47](/Users/Admin/Documents/l-ai-gateway/internal/access/tcp/server.go#L38) · `tcp.New`
- [Go HTTP/2 server.go:1002](/Users/Admin/.local/go/src/net/http/internal/http2/server.go#L1002) · `writeDataFromHandler`
- [Go HTTP/2 server.go:1268](/Users/Admin/.local/go/src/net/http/internal/http2/server.go#L1268) · `scheduleFrameWrite`
- [Go HTTP/2 server.go:1857](/Users/Admin/.local/go/src/net/http/internal/http2/server.go#L1857) · `onWriteTimeout`

### 触发条件

HTTP/2 客户端已经建立连接并允许发送 DATA，但随后停止读取整个 TCP 连接，或者网络发生持续写阻塞。

这与已有测试中停止读取某一个 HTTP/2 响应体存在重要区别。

### 源码证据

G07 在每帧写入前调用 `SetWriteDeadline`，默认期限为 5 秒，同时受请求截止时间约束。

Go 1.27.3 的 HTTP/2 实现中：

1. `writeDataFromHandler` 等待写入结果、连接退出或流关闭信号。
2. `onWriteTimeout` 将 `StreamError` 交给连接的帧调度器。
3. `resetStream` 排入 RST_STREAM。
4. 如果连接已有阻塞中的异步写，`scheduleFrameWrite` 直接返回。
5. RST_STREAM 完成写入后，`wroteFrame` 才进入 `closeStream` 并唤醒相关写者。

连接级写入保护由 `HTTP2Config.WriteByteTimeout` 提供。

当前 G04 设置了 `http.Server.WriteTimeout = 125s`，没有配置 `HTTP2Config.WriteByteTimeout`。HTTP/2 的 Server WriteTimeout 通过流级定时器实现，不能直接替代连接级写超时。

标准库 [writeWithByteTimeout](/Users/Admin/.local/go/src/net/http/internal/http2/http2.go#L326) 在连接写超时未启用时直接调用 `conn.Write`。

### 并发执行时序

```mermaid
sequenceDiagram
    participant H as Handler / Sink
    participant S as H2 连接调度器
    participant W as H2 异步写协程
    participant C as 停止读取的客户端
    participant T as 流级截止定时器

    H->>H: 获取输出额度并持有 Sink 锁
    H->>S: Write / Flush
    S->>W: 发送 DATA
    W->>C: TCP Write
    Note over W,C: 连接发送缓冲耗尽，写入阻塞
    T->>S: 5 秒到期，排入 RST_STREAM
    Note over S: 已有写入尚未结束，无法调度 RST
    Note over H: 等待写入结果或流关闭
    Note over H: 无法执行 defer release
    Note over H: Close 也需要等待 Sink 锁
```

### 根本原因

逐流超时的处理依赖连接帧调度器继续前进。当整个连接的实际网络写入无法前进时，当前入口缺少独立的连接级写入保护。

`ctx.Done()` 也不会直接中断已经进入的同步 `ResponseWriter.Write`。

### 影响范围

- Handler 可能超过单帧 5 秒期限仍无法退出。
- 当前帧占用的输出额度不能及时归还。
- G04 并发槽持续占用。
- 同一 HTTP/2 连接上的其他流可能一起停滞。
- 多个异常连接可能逐步耗尽实例的可用并发槽。

没有实际注入整条 TCP 连接黑洞，因此无法给出真实阻塞时长。源码能够确认当前实现缺少这条路径的独立时间上界。

### 建议修复

1. 在 G04 的 TCP 入口配置合理的 `HTTP2Config.WriteByteTimeout`。
2. 保留 G07 的逐流写期限。
3. 连接长期没有任何写入进展时由传输层回收连接。
4. 单流窗口耗尽时继续只终止对应流。
5. 不要使用额外的后台写协程包装阻塞的 `Write`，否则可能产生无法回收的写协程。

连接级 `WriteByteTimeout` 会随有效写入进展延长，仍需保留整体请求期限，并验证极慢持续写入的边界。

### 建议验证

增加两组独立的受控测试。

| 场景 | 预期 |
|---|---|
| 单流 HTTP/2 窗口耗尽，连接仍正常读取 | 仅慢流终止，兄弟流继续 |
| 整条 HTTP/2 TCP 连接完全停止读取 | 有界时间内回收连接、Handler、额度和并发槽 |

现有 `TestV21HTTP2FlowControl` 能证明第一类场景的部分行为，无法覆盖第二类。

---

## G07-P1-002 · 输出预算耗尽导致可写流无法发送错误终止帧

**级别 P1 · 阻塞 G08**

### 源码位置

- [internal/stream/buffer.go:23–33](/Users/Admin/Documents/l-ai-gateway/internal/stream/buffer.go#L23) · `Budget.take`
- [internal/stream/buffer.go:52–74](/Users/Admin/Documents/l-ai-gateway/internal/stream/buffer.go#L52) · `buffer.encode`
- [internal/stream/sink.go:178–189](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink.go#L178) · `Sink.interrupt`
- [internal/stream/wire.go:84–127](/Users/Admin/Documents/l-ai-gateway/internal/stream/wire.go#L84) · `Sink.frame`

### 触发条件

满足以下条件即可触发：

- 请求 A 已经提交首帧。
- 请求 A 的下游仍然可以正常写入。
- 请求 B 占用了剩余全局输出字节预算。
- 请求 A 收到上游中断。

### 并发执行时序

| 顺序 | 请求 A | 请求 B | 全局额度 |
|---|---|---|---|
| 1 | 写入首帧并释放缓冲 | 尚未写入 | 可用 |
| 2 | 等待上游下一事件 | 申请剩余额度 | 耗尽 |
| 3 | 收到上游 Fault | 阻塞于下游 Write | 耗尽 |
| 4 | `interrupt` 调用 `stop(true)` | 继续占用 | 耗尽 |
| 5 | 尝试编码错误帧 | 继续占用 | 申请失败 |
| 6 | 返回 `ErrBudget`，Sink 已关闭 | — | A 无法重试 |

### 源码证据

`interrupt` 首先终止 Sink，然后在下游上下文有效时调用 `frame(Fault)`。

错误帧与普通正文帧共用 `buffer.encode` 和 `Budget.take`，没有预留终止帧额度。

当前固定格式下：

- `data: [DONE]` 完整帧为 **14 字节**。
- 包含规范 UUID 的错误帧为 **169 字节**。

即使底层连接完全可写，剩余额度不足 169 字节时也无法发送错误事件。

上述交错可以通过两个 Sink、一个共享 Budget 和阻塞屏障确定性构造，无需大规模压力测试。

### 根本原因

全局限额正确限制了内存分配，但普通正文与协议终止帧共用全部额度，已提交请求没有受保护的终止资源。

### 影响范围

- V20 要求的一次 `error` 在预算耗尽时可能变为零次。
- 客户端只能观察到截断，无法取得约定的结构化错误事件。
- 正常完成时也可能因额度不足无法输出 `[DONE]`。
- 慢请求有能力影响其他已提交且可写的请求。

当前实现仍能确保不会伪造 `[DONE]` 或重复写头，因此问题集中在终止事件交付保障。

### 建议修复

在首次提交前确保每个已提交 SSE 流持有一份受全局限制的终止帧额度。

建议保留约 192–256 字节的有界终止空间，实际大小由编码格式决定。

- 错误终点与成功终点共用一份预留。
- 提交前无法获得额度时，允许返回普通 HTTP 错误。
- 终止或放弃请求时归还。
- 预留必须计入全局预算。
- 禁止通过绕开预算、无限等待额度来解决。

按每流预留 256 字节计算，20,000 流额外预算约为 4.88 MiB。

### 建议验证

新增确定性竞争测试：

- A 提交首帧。
- B 占满普通输出额度并阻塞。
- A 收到 Fault。
- 验证 A 只有一次 `error`、零次 `[DONE]`、一次 `WriteHeader`。
- 释放 B，验证所有额度归零。
- 对成功终点执行同样的竞争验证。

---

## G07-P1-003 · 取消竞争可能丢弃上游执行和费用证据

**级别 P1 · 阻塞 G08，属于跨卡接口问题**

### 源码位置

- [internal/ports/resume.go:45–56](/Users/Admin/Documents/l-ai-gateway/internal/ports/resume.go#L45) · `ReadStream`
- [internal/provider/openai/stream.go:43–53](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L43) · `stream.fail`
- [internal/provider/openai/stream.go:55–102](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L55) · `stream.Next`
- [internal/provider/httpclient/client.go:168–177](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L168) · `Failed`
- [docs/architecture.md:114](/Users/Admin/Documents/l-ai-gateway/docs/architecture.md#L114) · 取消和终结竞争规则

### 源码证据

G06 在生成过程中发生取消时，会通过 `httpclient.Failed` 保留一个 `domain.Failure`，并使用 `errors.Join` 同时携带上下文错误。

该 Failure 可以包含：

- 供应商请求 ID。
- 已执行或可能发送的证据。
- 已验证的 Usage 快照。
- 费用未知状态。

但是 `ports.ReadStream` 在 `current.Next(ctx)` 返回之后，优先进行了如下处理：

```go
e, err := current.Next(ctx)
if ctx.Err() != nil {
    return ctx.Err()
}
```

此时 G06 返回的带证据错误会被直接覆盖。

### 并发执行时序

```mermaid
sequenceDiagram
    participant U as 上游
    participant A as G06 Adapter
    participant R as ports.ReadStream
    participant C as 客户端取消
    participant E as 未来 G08 终结者

    U->>A: 已生成正文及可信 Usage
    A->>R: 已消费部分事件
    R->>A: Next
    C->>R: 取消请求
    R->>A: Close 上游
    A-->>R: Failure + context.Canceled
    Note over R: 优先返回 ctx.Err()
    R-->>E: 仅 context.Canceled
    Note over E: 无法从返回错误取得原 Failure
```

另外存在相邻的终点竞争窗口。G06 已完成 `End` 序列校验，随后发生取消，`ReadStream` 可能在调用消费函数之前丢弃该事件。当前接口没有完整表达终点证据和取消信号的先后关系。

### 根本原因

读取接口把取消优先级同时应用到了控制流和证据返回。

停止继续生成的决定可以立即生效，已经观察到的执行与费用证据仍需保留。

### 影响范围

- G08 使用 `errors.As` 获取 Failure 时可能失败。
- 终态记录可能缺少供应商执行信息。
- 已经获得的费用信息无法通过该错误返回路径继续传播。
- 完成和取消同时发生时可能缺少可供终结者判断的终点证据。

G08 尚未实现，因此本次没有证据证明已经发生错误扣费。可以确认的是现有接口路径会丢弃错误对象。

### 建议修复

- `ReadStream` 保留 `Next` 返回的可信 Failure，同时保留 `context.Canceled` 或 `context.DeadlineExceeded` 的判定能力。
- 明确可信 End 与取消同时出现时的裁决规则。
- 已观察到的 Usage、供应商请求 ID 和执行证据独立于下游是否继续投递。
- 保持取消后不得续读、重试或重新生成的约束。

保留 Failure 本身可优先考虑在 G02 接口实现内部完成，不一定需要改变公共函数签名。

### 建议验证

使用可控 `Stream.Next` 和同步屏障构造以下交错：

1. 返回带 Usage 的 Failure，同时取消父上下文。
2. 返回已验证的 End，同时取消父上下文。
3. 先取消，再返回普通正文。
4. 先观察到可信终点，再收到下游取消。

断言既能通过 `errors.Is` 判断取消，也能通过 `errors.As` 获取原始 Failure，并验证没有额外续读和重复终结。

---

## G07-P2-001 · 每事件存在多次堆分配与编码扫描

**级别 P2 · 不阻塞 G08**

### 源码位置

- [internal/stream/buffer.go:52–74](/Users/Admin/Documents/l-ai-gateway/internal/stream/buffer.go#L52) · `buffer.encode`
- [internal/stream/wire.go:30–58](/Users/Admin/Documents/l-ai-gateway/internal/stream/wire.go#L30) · `wire.content`
- [internal/stream/wire.go:84–127](/Users/Admin/Documents/l-ai-gateway/internal/stream/wire.go#L84) · `Sink.frame`

### 源码和编译器证据

每次编码使用两遍构建。

第一遍计算转义后的精确长度，第二遍写入已申请额度的数组。

实际编译器逃逸分析给出：

```text
buffer.go:53:6: moved to heap: measure
buffer.go:71:2: moved to heap: dst
buffer.go:66:15: make([]byte, len(b.data), n) escapes to heap
```

当前平台 `wire` 大小为 32 字节。

一次普通成功 SSE 帧的编码路径存在两个逃逸的 `wire` 对象和一个输出数组分配点。每帧完成后输出数组被释放引用，下一帧重新申请。

### 执行时序

单个请求依次进行：

1. UTF-8 校验。
2. 测量编码长度及 JSON 转义扫描。
3. 全局 Budget CAS。
4. 输出数组分配。
5. 再次执行 JSON 转义扫描。
6. Write 和 Flush。
7. 归还额度。

多个请求同时输出时，会共同访问 Budget 的原子计数器。

### 根本原因

当前实现优先保证编码前精确限额、单帧释放和简单的资源所有权。间接调用编码函数使两个临时对象发生逃逸。

### 影响

小 Token、高事件频率下，分配频率和 GC 工作量可能明显增加。

目前没有 Benchmark 证明这些操作已经成为实际吞吐瓶颈，也没有证据证明 Budget CAS 已出现严重竞争。

### 建议修复与验证

- 优先减少 `measure` 和 `dst` 的逃逸。
- 比较单次编码、预计算固定元数据和当前两遍编码的成本。
- 对小帧探索受全局额度约束的复用策略。
- 保持大帧及时释放。
- 使用 `-benchmem`、CPU Profile、Allocation Profile 验证收益。

不建议在缺少实测数据时直接引入大对象池或复杂的分片预算。

---

# 三、实际流式响应架构

## 3.1 当前实现边界

当前业务代码中尚未找到把 G06、`ports.ReadStream` 和 G07 完整接线的生产调用点。

现有证据包括：

- G06 对真实回环 HTTP 上游的读取测试。
- G02 `ReadStream` 的同步消费测试。
- G07 的独立 Sink 测试。
- `ReadStream` 与 G07 使用合成 Stream 的组合测试。
- G07 真实 TLS HTTP/2 下游测试。

以下图展示已经存在的组件和约定的调用关系。G08 部分明确标注为待接线。

## 3.2 流式响应时序图

```mermaid
sequenceDiagram
    participant C as 客户端
    participant H as G04 Handler
    participant E as G08 待接线
    participant R as ports.ReadStream
    participant A as G06 Adapter
    participant U as 模拟或实际上游
    participant S as G07 Sink
    participant B as 共享 Budget
    participant W as ResponseWriter

    C->>H: HTTP 请求
    H->>E: 已认证请求及 Context
    E->>A: Open
    A->>U: HTTP/1.1 POST
    U-->>A: SSE Response Body
    E->>R: ReadStream

    loop 同步读取和交付
        R->>A: Next(ctx)
        A->>U: 读取 SSE
        U-->>A: 原始事件
        A->>A: 分帧、解析、序列校验
        A-->>R: domain.Event
        R->>R: 来源与事件顺序校验
        R->>E: 同步 consume(event)
        E->>S: Emit(event)

        alt Start 或空内容或首帧前 Usage
            S-->>E: 暂不提交
        else 正文或合法 Finish
            S->>S: 测量编码长度
            S->>B: 申请输出容量
            B-->>S: 准入
            S->>S: 编码完整 SSE 帧
            S->>W: SetWriteDeadline
            opt 首次提交
                S->>S: committed = true
                S->>W: WriteHeader(200)
            end
            S->>W: Write
            S->>W: Flush
            W-->>C: 响应数据
            S->>B: 归还容量
            S-->>E: Emit 返回
        end
    end

    A-->>R: 已验证 End
    R->>E: consume(End)
    E->>E: 持久化终态，待 G08 实现
    E->>S: Emit(End)
    S->>W: 写入并刷新 DONE
    R->>A: Close
    E->>S: Close
```

核心特征是**同一个业务执行循环同步读取和写入**。

当 `Sink.Emit` 尚未返回时，`ReadStream` 不会继续调用下一次 `Next`。

## 3.3 各阶段的函数与资源

| 阶段 | 实际函数 | 缓冲与复制 | 阻塞点和取消 |
|---|---|---|---|
| 上游建连 | `Adapter.Open`、`Client.Post` | 请求编码、Transport 缓冲 | DNS、建连、TLS、响应头，受 Context 和超时约束 |
| 原始接收 | `sseparse.Reader.frame` | 默认 4 KiB Reader，按需扩容 | `ReadSlice`，由上游 Close 中断 |
| SSE 分帧 | `Reader.Next`、`parse` | 原地压缩多行 data，名称转字符串 | 帧完整之前持续读取 |
| 事件解析 | `stream.readEvents`、`decode`、`checkWire` | JSON Token 校验、结构体解码、文本字符串 | 同步 CPU 工作 |
| 事件暂存 | `stream.pending` | 最多一个已解析帧的事件组 | 没有异步生产队列 |
| 事件消费 | `ports.ReadStream` | Event 值传递、Sequence 与 Cursor | 同步等待 `Next` 和 `consume` |
| 输出预处理 | `Sink.Emit`、`Sequence.Accept` | UTF-8 校验、Usage 快照 | `TryLock` 冲突快速返回 |
| 输出编码 | `buffer.encode`、`Sink.frame` | 测量、申请容量、直接编码 | Budget 耗尽快速失败 |
| 响应写入 | `Sink.write` | 传入完整编码帧，底层协议可能复制 | `WriteHeader`、`Write`、`Flush` |
| 资源归还 | `Sink.stop`、`buffer.release`、`Stream.Close` | 清空引用、归还容量 | 受实际网络写退出影响 |

主要源码：

- [G06 adapter.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L111)
- [G06 stream.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L55)
- [SSE Reader](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L33)
- [ReadStream](/Users/Admin/Documents/l-ai-gateway/internal/ports/resume.go#L32)
- [G07 Sink](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink.go#L107)

---

# 四、Goroutine 与 Channel 生命周期专项审查

## 4.1 Goroutine 和 Channel 关系图

```mermaid
flowchart TB
    subgraph NET["Go net/http"]
        CONN["连接管理协程"]
        FRAME["H2 readFrames"]
        ASYNC["H2 异步帧写协程"]
        HANDLER["请求 Handler 协程"]
    end

    subgraph APP["同一个业务执行协程"]
        READ["ports.ReadStream"]
        NEXT["G06 Next"]
        PARSE["SSE 分帧及解析"]
        EMIT["G07 Sink.Emit"]
        WRITE["Write / Flush"]
    end

    subgraph CANCEL["取消路径"]
        CTX["Request / Attempt Context"]
        CALLBACK["AfterFunc 回调"]
        CLOSE["幂等 Stream.Close"]
    end

    subgraph LIMIT["实例共享资源"]
        BUDGET["Budget 原子字节计数"]
        EXPANSION["G06 大帧扩容槽 256"]
        JSON["非流式读取槽 32"]
    end

    subgraph UP["上游 HTTP/1.1 Transport"]
        RL["persistConn.readLoop"]
        WL["persistConn.writeLoop"]
        BODY["Response.Body"]
    end

    CONN --> HANDLER
    CONN --> FRAME
    CONN --> ASYNC
    HANDLER --> READ
    READ --> NEXT
    NEXT --> PARSE
    PARSE --> BODY
    BODY --> RL
    WL --> BODY
    READ --> EMIT
    EMIT --> WRITE
    WRITE --> ASYNC
    EMIT --> BUDGET
    PARSE --> EXPANSION
    NEXT -.非流式.-> JSON
    CTX --> CALLBACK
    CALLBACK --> CLOSE
    CLOSE --> BODY
```

G07 内部没有独立的生产者协程、消费者协程、发送队列或心跳协程。

## 4.2 生产路径的协程创建和退出

| 创建或管理位置 | 用途 | 正常退出 | 取消、异常及阻塞退出 |
|---|---|---|---|
| `net/http.Server` | 接入连接及 Handler | 请求结束或连接关闭 | 连接关闭、协议重置、服务关闭 |
| HTTP/2 `readFrames` | 读取连接帧 | 连接结束 | 读错误或连接关闭 |
| HTTP/2 `runHandler` | 每条已调度请求执行 Handler | Handler 返回 | 等待当前同步调用退出，受 P1-001 影响 |
| HTTP/2 `writeFrameAsync` | 潜在阻塞的连接帧写入 | 写入完成 | 连接写失败或关闭，当前缺少连接写进展超时 |
| H1 Transport `readLoop` | 上游持久连接读取与复用 | 连接退役 | 请求取消、读取错误、关闭、空闲超时 |
| H1 Transport `writeLoop` | 上游持久连接写入 | 连接退役 | 连接关闭或写入错误 |
| `ports.closeOnCancel` | 取消时关闭上游 | 未触发时停止回调 | 触发后等待幂等 Close 完成 |
| G06 `stream.Next` | 在阻塞读取时注册取消回调 | 读取返回后停止回调 | 取消或进度超时触发 Close |
| G04 `readBody` | 请求上传取消时解除读取 | 正文读取完成后停止 | 通过读截止或 Body.Close 中断 |
| G04 `Server.Serve` | 服务级关闭回调 | 服务退出时停止 | `http.Server.Close` 后通知完成 |

Go 标准库还存在建连、TLS、定时器、HTTP/1 后台读取和提前关闭响应体时的短生命周期辅助协程。它们由标准库管理，不能按 G07 独立业务协程计数。

Go 1.27.3 的上游 Transport 在部分提前关闭路径还可能执行有界响应体排空，相关实现限制为 256 KiB 和 50 ms。取消后观察到的网络结束时刻应通过回环测试单独测量。

## 4.3 Channel 与 Buffer 容量

| 资源 | 容量 | 作用 |
|---|---:|---|
| G07 生产事件 Channel | 0 个 | 同步调用 |
| G07 输出缓冲初始容量 | 0 B | 首次编码按需分配 |
| G07 SSE 单帧 | 256 KiB | 包含完整编码后的 SSE 帧 |
| G07 JSON 响应 | 默认 1 MiB | 可配置总量 |
| G06 SSE Reader | 默认 4 KiB | `bufio.Reader` |
| G06 常规帧工作水位 | 64 KiB | 按需扩容 |
| G06 大帧扩容槽 | 256 个 | 64 MiB / 256 KiB |
| G06 非流式读取槽 | 32 个 | 限制同时读取 JSON 响应 |
| G04 活跃请求槽 | 默认 32 个 | 实例业务准入 |
| G04 等待槽 | 默认 32 个 | 默认等待 100 ms |
| G04 TCP 连接槽 | 构造参数决定 | 握手前限制 |
| H2 `wantWriteFrameCh` | 8 个/连接 | Handler 向调度器交付写帧请求 |
| H2 `serveMsgCh` | 8 个/连接 | 控制消息 |
| H2 `wroteFrameCh` | 1 个/连接 | 异步写结果 |
| H2 `readFrameCh` | 无缓冲 | 读取帧交付 |
| H2 `bodyReadCh` | 无缓冲 | 请求体读取通知 |
| H2 单次写结果 Channel | 1 个 | 等待帧写结果 |
| 上游 H1 `reqch`、`writech` | 各 1 个/连接 | Transport 请求调度 |
| 上游 H1 `writeErrCh` | 1 个/连接 | 写入结果 |

标准库 Channel 参数来自本机 Go 1.27.3 实现，升级 Go 版本后需要重新核对。

G06 的 `pending` 是同步切片。单个 SSE 数据帧最多产生正文、Finish、Usage 三类事件，非流式响应再包括 Start、End，逻辑长度最大为五个事件。没有跨多帧持续积压的机制。

## 4.4 G07 测试中的显式协程

| 源码位置 | 数量 | 同步方式 | 退出方式 |
|---|---:|---|---|
| [limits_test.go:34](/Users/Admin/Documents/l-ai-gateway/internal/stream/limits_test.go#L34) | 1 | `entered` 无缓冲，`done` 容量 1 | 模拟写超时后返回 |
| [limits_test.go:235](/Users/Admin/Documents/l-ai-gateway/internal/stream/limits_test.go#L235) | 12 | `release` 屏障，`results` 容量 12 | 预算拒绝或屏障释放后返回 |
| [http_test.go:27–66](/Users/Admin/Documents/l-ai-gateway/internal/stream/http_test.go#L27) | 由 httptest 创建 | `done` 容量 1，`sendLarge` 无缓冲 | H2 请求结束或 Context 取消 |

现有测试中未发现重复关闭 Channel、向已关闭 Channel 发送数据、未配对的 WaitGroup 或取消后永久阻塞的业务事件发送。

## 4.5 并发安全判断

| 检查项 | 判断 |
|---|---|
| 多个协程同时执行同一个 Sink 的 Emit | `TryLock` 拒绝并发调用 |
| 重复 Close | `closed` 在互斥锁下保护 |
| `Committed()` 并发读取 | 使用 `atomic.Bool` |
| Budget 并发申请 | CAS 保护上限 |
| Budget 重复归还 | `release` 清空切片，后续归还为零 |
| 取消与读取竞争 | G06 `sync.Once`、G02 `sync.OnceValue` 保护关闭 |
| 取消与写入竞争 | Context 无法直接打断正在执行的任意 Write |
| Write 阻塞时并发 Close | Close 等待 Sink 锁，受 P1-001 影响 |
| WaitGroup 永久等待 | G07 无 WaitGroup |
| 意外重复创建异步生产者 | 未发现 |

---

# 五、背压与慢客户端治理

## 5.1 当前背压模型

G07 采用同步背压。

```text
读取一个上游事件
    ↓
完整解析
    ↓
编码一个下游事件
    ↓
Write
    ↓
Flush
    ↓
归还输出容量
    ↓
读取下一个上游事件
```

该模型天然限制了应用层读取速度。

当客户端速度下降时，已经进入网络栈的数据仍可能继续缓冲。当协议流控窗口、Transport 缓冲或操作系统发送缓冲耗尽后，业务执行循环停止推进。

这能够避免应用层无界队列，但不能保证上游模型在同一时刻停止生成和计费。

## 5.2 八种典型情形

| 情形 | 当前行为 | 判断 |
|---|---|---|
| 客户端每秒只能接收少量数据 | 同步写入逐渐变慢，每帧受写期限约束 | 基本合理 |
| 客户端完全停止读取 TCP | 内核发送缓冲耗尽后阻塞 | H2 存在 P1-001 |
| 输出中途网络阻塞 | 已生成帧持续占用额度，等待 Write 返回 | 依赖真实传输期限 |
| 上游持续高速输出 | G07 阻塞期间暂停调用 Next | 无应用层无限积压 |
| 多个慢客户端 | 分别持有 Handler、并发槽及输出额度 | 全局资源可能耗尽 |
| 单连接多条请求 | H2 窗口独立，连接写入共享 | 单流受控，整连接仍共享故障 |
| 写入超时 | 终止 Sink，取消尝试，归还额度 | 前提是 Write 确实返回 |
| 全局额度耗尽 | 快速返回 `ErrBudget` | 不等待，但存在 P1-002 |

## 5.3 全局内存预算

[buffer.go:15–74](/Users/Admin/Documents/l-ai-gateway/internal/stream/buffer.go#L15) 的设计有几个明确优点：

- 按底层数组容量收费。
- 大数组分配前检查额度。
- 扩容期间同时计算新旧数组。
- 不允许多个请求共同突破额度。
- 释放时清空原切片引用。
- 额度耗尽时快速失败。
- SSE 帧发送结束后立即释放。
- 没有为每个流预分配 256 KiB。

JSON 扩容的目标容量相当于：

```text
newCapacity = max(required, min(oldCapacity × 2, responseLimit))
```

扩容必须先取得新数组的完整额度，复制后才能归还旧数组额度。

这避免了预算紧张时每追加一个字节就复制整个响应的退化行为。

**全局预算只覆盖 G07 主动申请的输出数组容量。**

以下资源不在其保护范围内：

- 请求体与请求 DTO。
- G06 的原始 SSE 帧。
- JSON 解码器内部缓冲。
- 解析后的文本字符串。
- Go HTTP/2 帧缓冲。
- 上游 Transport 读写缓冲。
- TLS 和内核 Socket 内存。
- Goroutine 栈。
- 已释放引用、尚未被 GC 回收的对象。

此外，必须由未来装配层向所有请求传入同一个实例级 Budget。当前 G07 只提供这一能力，尚无生产装配可以验证实例共享关系。

## 5.4 G06 上游扩容额度的保护范围

[sseparse/reader.go:53–90](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L53) 使用 256 个大帧扩容槽。

当帧超过 64 KiB 时取得一个槽，并分配最大 256 KiB 的数组。

槽位在 `frame()` 返回时释放。返回的数组仍会被 `Reader.Next`、`parse` 和后续 JSON 解码使用。

因此，64 MiB 限制覆盖并发大帧组装阶段，不能直接解释为整个上游 SSE 数据生命周期的最大内存。

当前没有证据证明该行为已经引发内存耗尽，容量规划时必须计入这部分额外开销。

---

# 六、SSE 协议与响应提交状态

## 6.1 响应提交状态机

实际实现使用以下字段表达状态：

- `domain.Sequence`
- `Sink.committed`
- `Sink.closed`
- `Sink.hasUsage`

下图为这些字段对应的逻辑状态。

```mermaid
stateDiagram-v2
    [*] --> Uncommitted

    Uncommitted --> Uncommitted: Start / 空文本 / 暂存 Usage
    Uncommitted --> Committed: 非空正文或合法 Finish
    Uncommitted --> Failed: 能力错误 / 解析错误 / 预算拒绝
    Uncommitted --> Cancelled: 请求取消

    Committed --> Streaming: 首次 Write 和 Flush 成功
    Committed --> Failed: 首次写失败或短写

    Streaming --> Streaming: 正文 / Usage / Finish
    Streaming --> Completed: 合法 End 且 DONE 写成功
    Streaming --> Interrupted: 上游 Fault 或非法顺序
    Streaming --> Cancelled: 请求取消
    Streaming --> Failed: 写入失败或 Flush 失败

    Interrupted --> [*]: 最多一次错误事件
    Completed --> [*]
    Failed --> [*]
    Cancelled --> [*]
```

`Committed` 一旦置位不会回退，即使首次写入一个字节也没有成功。

这些逻辑状态用于解释交付行为。当前 Sink 没有对外暴露能够分别查询 Completed、Cancelled 和 Interrupted 的独立枚举。

## 6.2 协议检查结果

| 检查项 | 结果 | 证据 |
|---|---|---|
| 有效正文之前提交 200 | 通过 | Start、空文本、单独 Usage 均提前返回 |
| role 触发首次提交 | 通过 | G06 忽略单独 role，G07 Start 不提交 |
| 心跳触发首次提交 | 通过 | G06 跳过 ping，G07 无主动心跳 |
| 空 delta 触发首次提交 | 通过 | G07 再次检查空文本 |
| Usage 单独触发首次提交 | 通过 | 最新快照暂存 |
| 合法无正文完成 | 通过 | 有效 Finish 可以首次提交 |
| 重复 WriteHeader | 通过 | committed 原子标记 |
| 首次写失败后回退未提交状态 | 通过 | 写失败仍保持 committed |
| 已提交后写普通 HTTP 错误 | G07 内通过 | G08 调用方仍需尊重 Committed |
| 上游中断 | 部分通过 | 预算耗尽存在 P1-002 |
| 重复 DONE | 通过 | Sequence 和 closed 双重保护 |
| 异常 EOF 被解释为成功 | 通过 | 必须观察到合法 End |
| Flush 错误传播 | 通过现有测试 | 使用 ResponseController.Flush |
| Partial Write | 通过 | 显式处理短写及带错误的部分写 |
| 资源释放和正常结束分离 | 通过 | Close 不制造 End |

### 空响应

[domain/event.go:89–110](/Users/Admin/Documents/l-ai-gateway/internal/domain/event.go#L89) 要求 End 前存在有效 Finish。

允许的结束原因是：

- `stop`
- `length`
- `content_filter`

合法空回答能够正确输出角色、结束原因和成功终点。

### 异常 EOF

[ports/resume.go:53–62](/Users/Admin/Documents/l-ai-gateway/internal/ports/resume.go#L53) 对无法安全续读的 EOF 返回中断错误。

[G07 sink_test.go:247–269](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink_test.go#L247) 进一步验证 Finish 后提前 EOF 不会产生 `[DONE]`。

这里有一个必须留给 G08 的调用责任。`ReadStream` 返回中断后，需要由同一个写者通知 Sink 输出 Fault。现有组合测试手动执行了这一动作。

### 错误帧与错误传播

[Sink.Emit](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink.go#L123) 在已经提交时接收到显式 Fault，会调用 `interrupt(nil)`。

如果错误帧交付成功，`Emit` 可以返回 `nil`。它表示该错误事件已经成功交付。

上游失败原因仍应由 `ReadStream` 或调用者独立保留，不能用错误帧写入成功判断上游执行成功。

## 6.3 ResponseController 与包装器

[common/http.go:15–18](/Users/Admin/Documents/l-ai-gateway/internal/access/common/http.go#L15) 实现了标准 `Unwrap`。

当前调用关系为：

```text
Sink
  → http.ResponseController
  → common.response.Unwrap()
  → 实际协议 ResponseWriter
```

[Go ResponseController 源码](/Users/Admin/.local/go/src/net/http/responsecontroller.go#L47) 的 Flush 能力查找顺序为：

1. `FlushError() error`
2. `http.Flusher`
3. `Unwrap() http.ResponseWriter`

这意味着未来如果出现只实现 `Flush()` 的中间件，即使其同时提供 `Unwrap()`，也可能提前截断底层的 Flush 错误传播。

当前 G04 包装器没有这个问题。G07 测试使用两层包装器验证了控制能力传递。

写入截止时间不受支持时，G07 在提交前返回错误。对应测试见 [wire_test.go:181](/Users/Admin/Documents/l-ai-gateway/internal/stream/wire_test.go#L181)。

### 仍需注意的传输语义

Go 的 `Flush` 成功只能说明当前协议实现接受并处理了刷新操作，不能证明最终客户端已经读取数据。

同样，在 `Write` 成功后检测到取消并跳过显式 Flush，也不意味着已经进入标准库缓冲的数据一定不会上网。HTTP/1 Handler 返回时仍存在 [finishRequest](/Users/Admin/.local/go/src/net/http/server.go#L1714) 的收尾刷新路径。

因此 G08 应分别记录上游完成、下游交付结果和费用证据。

---

# 七、取消与资源释放

## 7.1 取消时序图

```mermaid
sequenceDiagram
    participant C as 客户端
    participant H as HTTP Handler
    participant X as 请求 Context
    participant R as ReadStream
    participant A as G06 Stream
    participant S as G07 Sink
    participant B as Budget
    participant U as 上游连接

    C->>H: 断开或取消单条请求
    H->>X: 取消请求 Context
    X-->>R: 取消信号
    X-->>A: AfterFunc 触发 Close
    A->>A: sync.Once
    A->>U: cancel + Body.Close

    alt 正在上游读取
        U-->>A: Read 返回错误
        A-->>R: Failure 和取消错误
        R-->>H: 结束消费
    else 正在下游写入
        Note over S: 等待底层 Write 或 Flush 返回
        S->>S: 检查 Context 或传输错误
        S->>B: 归还当前帧
        S->>A: 取消当前尝试
    else 正在事件之间等待
        R->>R: 检查 Context
    end

    H->>S: defer Close
    S->>B: 归还剩余容量
    R->>A: 幂等 Close
    Note over H: 未来 G08 使用独立限时上下文清理账务
```

## 7.2 资源最终所有者

| 资源 | 所有者 | 释放方式 |
|---|---|---|
| 下游 ResponseWriter | net/http Handler | Handler 返回后由协议层收尾 |
| Sink | 每请求构造它的调用方 | 立即注册 `defer sink.Close()` |
| SSE 输出数组 | `Sink.frame` | 每帧结束 `defer release()` |
| JSON 输出数组 | Sink | 正常 End、失败或 Close |
| Attempt 取消函数 | 上游尝试创建方 | 异常时 Sink 调用，调用方仍需负责正常清理 |
| 上游 Stream | `ports.ReadStream` | `closeOnCancel` 与 defer |
| Response.Body | G06 Stream | `sync.Once` 保护的 Close |
| 上游读取期限 | G06 `Next` | 停止 AfterFunc，释放派生 Context |
| 活跃请求槽 | G04 admission | Handler 返回时 defer release |
| 账务终结 | 未来 G08 | 独立且有界的清理 Context |

## 7.3 取消专项判断

**能够确认的正确行为**

- 没有后台业务生产者在取消后继续向队列发送。
- 上游 Close 可以与 Next 并发执行。
- 多个取消来源最终进入幂等关闭。
- 写入失败不会产生第二次响应。
- 已取消时跳过后续主动 Flush。
- 未完成的 JSON 响应可以通过 Close 归还额度。
- 正常结束不会制造额外错误事件。

**需要特别注意的边界**

`ports.Sink` 接口仅定义 `Emit` 和 `Committed`，没有 `Close`。

实际 G07 Sink 提供了 Close。未来 G08 的工厂必须保存具体资源的关闭能力，否则在上游提前退出、最终没有 End 和 Fault 的情况下，非流式缓冲将缺少明确的归还路径。

这一点可以通过工厂返回具体 Sink 或同时返回清理函数解决，当前没有充分理由强制修改公共端口。

此外，`Sink.Close` 需要取得互斥锁，无法抢占已经进入的阻塞写入。该行为进一步说明 P1-001 必须从传输层解决。

---

# 八、内存与 CPU 性能分析

## 8.1 固定结构大小

以下大小来自本机 Go 1.27.3、darwin/arm64 的编译器类型布局检查。

| 结构 | 大小 | 生命周期 |
|---|---:|---|
| `stream.Sink` | 248 B | 每请求 |
| `http.ResponseController` | 16 B | 每请求 |
| `stream.buffer` | 40 B | 包含在 Sink 中 |
| `stream.wire` | 32 B | 编码临时对象 |
| `stream.Budget` | 16 B | 实例共享 |
| G07 初始输出数组 | 0 B | 按需分配 |
| G07 事件 Channel | 0 B | 不存在 |

G07 每请求直接固定对象的名义大小约为：

```text
248 B + 16 B = 264 B
```

这个数值没有包含对象所在分配器大小等级、字符串底层存储、Context、请求 DTO、接口实现对象、协议缓冲或 Goroutine 栈。

## 8.2 单流最大缓冲

### SSE

单个编码后事件最多 256 KiB。

该上限包括：

- `data:` 标记。
- JSON 元数据。
- 模型别名。
- 消息内容。
- JSON 转义膨胀。
- SSE 空行终止符。

因此 256 KiB 的原始文本通常无法作为一个完整 SSE 事件交付。

原始控制字符还可能在 JSON 转义后扩大至六倍，当前实现对最终编码大小进行了再次检查。

### 非流式 JSON

默认最大响应为 1 MiB。

扩容正在进行时，新旧数组可能同时存活。单流输出数组的瞬时容量理论上可以接近 2 MiB，仍受共享 Budget 的申请约束。

当前实现没有重复复制已经完成的整个响应。普通追加直接写入尾部，只有容量增长需要复制原有内容。

## 8.3 并发内存估算

### 假设与公式

设：

- `N` 为同时活跃的 SSE 请求数。
- `A` 为当前正在编码或写入的请求数，`A ≤ N`。
- `G` 为实例共享输出字节预算。
- `J` 为非流式响应当前占用的共享额度。
- `F` 为单条流正在持有的平均编码帧容量。

计算公式如下。

```text
G07 固定结构        = N × 264 B + 16 B

普通输出缓冲        = A × F

单帧上限理论需求    = A × 256 KiB

受预算保护的 SSE 容量
                    ≤ min(A × 256 KiB, max(G - J, 0))

最小 Handler 栈估算 = N × 2 KiB
```

本机 Runtime 的 [stackMin](/Users/Admin/.local/go/src/runtime/stack.go#L78) 为 2 KiB。实际初始栈可由 Runtime 调整，使用过程中也会扩容。

以下表格以所有流同时持有一帧作为保守计算条件。

### G07 自身输出内存

单位均为 MiB。

| 并发流 | 固定结构 | 225 B 小帧示例 | 64 KiB 常规水位 | 256 KiB 理论需求 | Handler 最小栈 |
|---:|---:|---:|---:|---:|---:|
| 1,000 | 0.25 | 0.21 | 62.50 | 250.00 | 1.95 |
| 5,000 | 1.26 | 1.07 | 312.50 | 1,250.00 | 9.77 |
| 10,000 | 2.52 | 2.15 | 625.00 | 2,500.00 | 19.53 |
| 20,000 | 5.04 | 4.29 | 1,250.00 | 5,000.00 | 39.06 |

225 B 小帧来自当前编码格式的静态长度计算，假设 UUID 长度 36、逻辑模型名长度 7、时间戳 10 位、首段正文 4 个普通 ASCII 字节。

64 KiB 为仓库 [benchmark.md:45](/Users/Admin/Documents/l-ai-gateway/docs/benchmark.md#L45) 使用的容量规划水位，不能认为每条实际 SSE 流都会长期持有这么多内存。

尤其是 G07 在帧间等待时，输出数组容量已经归零。

### 额外协议与运行时开销

当前 G06 出站使用 HTTP/1.1，活跃的长响应不能像 HTTP/2 那样在同一连接上并行复用多个请求。

为便于估算，假设每个活跃请求对应：

- 1 个 Handler。
- 1 个活跃上游 HTTP/1.1 连接。
- 2 个上游持久连接读写协程。
- G06 默认 4 KiB `bufio.Reader`。
- HTTP/1.1 Transport 默认读写缓冲各 4 KiB。
- 下游 HTTP/2 Handler 默认 4 KiB 写缓冲。

据此得到：

```text
三条协程最小栈参考 = N × 6 KiB

已知协议缓冲参考   = N × (4 + 4 + 4 + 4) KiB
                    = N × 16 KiB
```

| 并发流 | 三条协程最小栈参考 | 已知用户态协议缓冲参考 |
|---:|---:|---:|
| 1,000 | 5.86 MiB | 15.63 MiB |
| 5,000 | 29.30 MiB | 78.13 MiB |
| 10,000 | 58.59 MiB | 156.25 MiB |
| 20,000 | 117.19 MiB | 312.50 MiB |

还需另外计算连接级协程、TLS、HTTP/2 调度队列、上游解析、请求体、Runtime 元数据、GC 余量和内核 Socket 开销。

这些数字不能直接相加作为生产 RSS 预测，也没有证明当前网关具备上述并发容量。

**当前 G04 默认只允许 32 个活跃请求和 32 个等待请求。** 1,000 至 20,000 条流的估算属于未来扩容模型。

## 8.4 全局预算的实际保护能力

假设未来配置共享 G07 输出预算为 64 MiB，且暂时没有非流式响应占用。

| 平均在途帧容量 | 最多同时持有的帧数 |
|---:|---:|
| 1 KiB | 65,536 |
| 4 KiB | 16,384 |
| 16 KiB | 4,096 |
| 64 KiB | 1,024 |
| 256 KiB | 256 |

这里的 64 MiB 是容量计算示例，当前没有 G08 生产配置可以确认具体预算值。

达到容量上限后，G07 会拒绝新输出分配。这个机制限制输出数组的逻辑占用，也带来了 P1-002 中已确认的终止帧竞争。

## 8.5 CPU 和分配逐项检查

| 项目 | 结论 |
|---|---|
| 单请求大规模固定预分配 | 未发现 |
| Channel 预分配 | G07 无事件 Channel |
| Slice 初始容量 | SSE 初始 nil |
| Slice 扩容 | JSON 几何增长，SSE 按帧申请 |
| 无限制 `bytes.Buffer` | 生产 G07 未使用 |
| `[]byte` 与 `string` 转换 | 数字编码存在临时转换，编译器显示该字符串不逃逸 |
| SSE 重复 JSON 解码 | G07 没有重新解码 JSON |
| 上游解析 | G06 存在严格 Token 校验及 DTO 解码两遍处理 |
| `fmt.Sprintf` 热路径 | G07 未发现 |
| 每事件对象分配 | 确认存在，见 P2-001 |
| 每次复制整个响应 | SSE 无，JSON 仅扩容时复制 |
| `sync.Pool` | G07 未使用 |
| 超大对象池化残留 | G07 未发现 |
| 小切片引用大数组 | G07 帧结束后清空引用，未发现持续保留正文 |
| 锁竞争 | Sink 锁为请求私有，Budget CAS 为实例共享热点候选 |
| 定时器 | 每帧设置并清除写期限，G06 每次实际读取注册进度期限 |
| 高频 Flush | 按完整事件刷新，符合当前协议基线 |

### Timer 成本

Go HTTP/2 中的 `SetWriteDeadline` 通过连接控制消息管理流级定时器。

当前实现对每个非终止事件执行一次设置和一次清除。这可能在大量小事件下形成额外调度和 Timer 成本。

G06 的 `Next` 在没有待消费事件时也创建带截止时间的 Context，并注册 `AfterFunc`。

这些是值得测量的路径。当前没有足够性能数据将它们认定为已发生的瓶颈。

---

# 九、HTTP/1.1、HTTP/2 与未来 LQUIC HTTP/3 兼容性

## 9.1 当前 G07 的协议耦合检查

| 检查项 | 实际情况 | 结论 |
|---|---|---|
| 强依赖 TCP Socket | 没有直接访问底层 Socket | 通过 |
| 强制 HTTP/1.1 Chunked | 没有手动编码 Chunked | 通过 |
| 强制设置 Connection | 主动移除逐跳头 | 通过 |
| 强制设置 Transfer-Encoding | 主动移除 | 通过 |
| 依赖具体 ResponseWriter 类型 | 使用标准接口 | 通过 |
| 依赖 Hijacker | 未使用 | 通过 |
| 支持 ResponseController | 已实现 | 通过 |
| 单流取消主动关闭整个连接 | G07 仅调用注入的 CancelFunc | 通过接口设计 |
| 单请求写 Deadline | 使用标准控制器 | 取决于底层实现 |
| 同连接请求隔离 | H2 已有真实回环测试 | 存在 P1-001 边界 |
| SSE Content-Length | 不固定长度 | 通过 |
| 禁止中间层变换 | 设置 no-transform、X-Accel-Buffering | 符合预期，代理配置仍需验证 |

G07 对未来 HTTP/3 的接口适配基础较好。

其核心没有绑定 TCP、HTTP/1.1 分块格式或者特定的标准库私有响应类型。

## 9.2 LQUIC 接入前必须核对的能力

根据 [operations.md](/Users/Admin/Documents/l-ai-gateway/docs/operations.md#L29) 的固定版本计划，未来 G13 应验证：

1. `http.ResponseController.SetWriteDeadline` 能映射到单条 QUIC Stream。
2. 清除写期限不会影响同连接其他流。
3. 阻塞中的 Write 和 Flush 能在截止后退出。
4. Flush 错误能够向 Handler 传播。
5. 客户端取消能够传递到请求 Context。
6. 单流 RESET 不关闭整个 QUIC 连接。
7. 连接级和流级流控耗尽时仍然存在资源回收路径。
8. 传输层内部发送队列具有可验证的字节上限。

## 9.3 是否必须改变现有接口

**当前没有发现必须修改 `ports.Sink` 或 `domain.Event` 才能接入 LQUIC 的证据。**

如果未来固定版本的 LQUIC ResponseWriter 缺少必要能力，可优先在 G13 协议适配层补齐：

- `SetWriteDeadline(time.Time) error`
- `FlushError() error`
- `Unwrap() http.ResponseWriter`
- 单流取消和阻塞写中断能力

其中普通 `http.Flusher` 的无错误返回形式仍需特别评估。

本轮没有拉取或修改外部 LQUIC 仓库，也没有运行 UDP 或 HTTP/3 集成测试。G13 尚未开发不会单独阻塞当前 G07。

---

# 十、故障场景与测试覆盖

## 10.1 十四项故障场景

| # | 场景 | 现有证据 | 审查判断 |
|---:|---|---|---|
| 1 | 首个 Token 前客户端取消 | G06 `TestCancelAndClose`、G02 取消测试 | 部分覆盖，缺完整下游链路 |
| 2 | 首个 Token 后取消 | G07 `TestCancelOrTimeoutBeforeFlush` | 模拟覆盖，缺真实组合链路 |
| 3 | 客户端读取一半后停读 | `TestV21HTTP2FlowControl` | 已覆盖 H2 单流窗口 |
| 4 | 下游 Write 阻塞 | `TestV21SlowWriter` | 模拟通过，整连接阻塞未覆盖 |
| 5 | Flush 返回错误 | `TestWriteFailureIsTerminal/flush` | 通过 |
| 6 | 首次 Write 部分成功 | `TestWriteFailureIsTerminal`、`TestJSONPartialWrite` | 通过 |
| 7 | 上游生成期间异常终止 | `TestV20ReadStreamEOF`、G06 `TestV18Interrupted` | 通过独立路径 |
| 8 | 上游连续发送超大事件 | G06 `TestBounds`、G07 两个 FrameLimit 测试 | 单次超限覆盖，连续冲击未覆盖 |
| 9 | role 后立即失败 | `TestV19RoleThenFault` | Sink 边界通过 |
| 10 | 正常完成但无 Usage | `TestJSONOnce`、`TestEmptyCompletionAndEarlyUsage` 及无 Usage 的成功 SSE 路径 | 交付通过，账务待 G08 |
| 11 | 多个取消信号同时到达 | 幂等 Close 与独立取消测试 | 缺同时触发的组合测试 |
| 12 | 客户端取消与正常完成同时发生 | 无完整确定性交错测试 | 存在 P1-003 |
| 13 | 全局额度耗尽 | `TestSharedBudget`、`TestConcurrentBudget` | 基础竞争通过，终止帧存在 P1-002 |
| 14 | 大量并发请求同时取消 | 无专项测试 | 缺证据 |

## 10.2 V19–V21 正式验收矩阵

验收依据为 [tests/acceptance.csv:20–22](/Users/Admin/Documents/l-ai-gateway/tests/acceptance.csv#L20) 和 [tasks/G07.md](/Users/Admin/Documents/l-ai-gateway/tasks/G07.md#L15)。

| 用例 | 正式要求 | 实际测试 | 独立审查结果 |
|---|---|---|---|
| V19 | role 后出错，不提交 200，可映射 502 | 3/3 通过 | **现有 Sink 边界满足** |
| V20 | 提交后异常中断，可写时一次 error、零 DONE、无重复写头 | 两个 V20 测试均 3/3 通过 | **未完全满足**，存在 P1-002 |
| V21 | 写阻塞超限或单帧超过 256 KiB，取消、释放额度、其他流继续 | 三个限制测试及 H2 测试均 3/3 通过 | **未完全满足**，存在 P1-001 |

### V19

[TestV19RoleThenFault](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink_test.go#L94) 验证了：

- 无提前响应头。
- 零次 Write。
- 零次 Flush。
- 未设置写截止。
- `Committed()` 为 false。
- 调用方可以正常写入 502 或 422。

实际将 G06 的角色块解析、失败映射、G07 和最终 HTTP 502 串起来仍属于 G08。

### V20

[TestV20OneErrorNoDone](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink_test.go#L144) 和 [TestV20ReadStreamEOF](/Users/Admin/Documents/l-ai-gateway/internal/stream/sink_test.go#L247) 验证了正常预算条件下的终止保护。

缺少已提交请求与其他请求争用全部输出资源时的错误帧验证。

### V21

[TestV21HTTP2FlowControl](/Users/Admin/Documents/l-ai-gateway/internal/stream/http_test.go#L19) 使用真实 TLS、验证证书、HTTP/2 和 16 KiB 单流接收窗口，并尝试写入 128 KiB 内容。

该测试有实际价值，已验证同一连接上的兄弟请求可以完成。

但测试当前只验证慢流最终返回错误、尝试取消、保持 committed 和预算清零。它没有严格断言：

- 写失败的具体原因。
- 实际发生超时的时间范围。
- 兄弟请求与慢流阻塞确实存在重叠。
- 整条 TCP 连接停止读取时的回收行为。

因此不足以证明所有慢读故障均受同一个写期限保护。

---

# 十一、待验证风险列表

以下项目尚未获得足够证据，不计入已确认缺陷数量。

| 风险 | 当前证据缺口 | 建议验证 |
|---|---|---|
| 非流式响应最终编码发生在 End | 最后的 Usage 和 JSON 闭合字符可能在持久化后才发现超限 | 构造仅最终后缀超限的边界测试 |
| 大量并发取消 | 缺 Handler、上游连接、Budget、协程同步回收统计 | 分批受控取消和排空检查 |
| G06 大帧扩容额度 | 释放时机早于 JSON 解码结束 | Heap Profile 观察同时存活的大数组 |
| Budget 原子热点 | 只有正确性竞争测试 | 多核并行小帧 Benchmark |
| 短事件高频 Timer | 缺 CPU 与分配数据 | 不同事件速率下的 CPU Profile |
| G04 与 G07 真实包装链 | 当前使用等价 Unwrap 测试包装器 | 真实 Handler 加 TLS h2 组合测试 |
| HTTP/1.1 真实慢读 | 当前 G07 主要依靠模拟 Writer 和 H2 | 小发送缓冲的受控 H1 回环测试 |
| 响应提交后的取消 | 标准库已有缓冲数据可能继续发送 | 对端实际读取字节与取消时间对照 |
| 全局预算共享 | 当前没有 G08 装配路径 | 跨入口、跨租户共享实例验证 |
| LQUIC Flush 和 Deadline | 实际实现尚未集成 | G13 单流及连接级故障验证 |

非流式最终编码还需要特别审视 [wire.go:131–155](/Users/Admin/Documents/l-ai-gateway/internal/stream/wire.go#L131)。

`Finish` 之后，最终 Usage 和闭合字符由 `Emit(End)` 追加。若未来 G08 在调用 End 前已经持久化成功，仍可能遇到可提前发现的本地容量不足。建议在 G08 接线设计时明确最终响应预校验和交付失败之间的边界。

---

# 十二、G08 前必须完成的修复

## 12.1 必须解决

| 优先顺序 | 修复内容 | 责任范围 | 放行证据 |
|---:|---|---|---|
| 1 | HTTP/2 整连接零写入进展的超时回收 | G04/G07 | 受控整连接阻塞测试，Handler、额度、槽位全部回收 |
| 2 | 保护已提交响应的错误和成功终止帧额度 | G07 | 普通额度耗尽情况下 V20 仍满足 |
| 3 | 保留 `ReadStream` 取消时的 Failure 和可信终点证据 | G02/G06 | 确定性取消竞争测试 |
| 4 | 验证实际单流取消与多流隔离 | G07 及现有传输测试 | 同连接兄弟流继续，所有额度最终归零 |

## 12.2 G08 必须遵守的资源所有权

在后续接线时应明确以下责任：

- 每个请求只创建一个 Sink。
- 所有请求共享实例级输出 Budget。
- Sink 使用下游请求 Context。
- `Config.Cancel` 只绑定当前上游尝试。
- Sink 初始化成功后立即注册 Close。
- 上游流交给 `ReadStream` 统一关闭。
- 同一个同步消费函数拥有响应写入权。
- 未提交错误由引擎映射为普通 HTTP 错误。
- 已提交错误只能尝试一次合法错误事件。
- 可信终态持久化后才能发送成功终点。
- 账务清理使用独立且有限时的 Context。
- 下游写失败不得推翻已经发生的上游成本。
- 未确认费用继续保留 PENDING。

这些是已有架构约定需要在实际接线中落实的责任。本次未进行任何 G08 开发。

---

# 十三、后续独立性能优化建议

以下工作可以在正确性问题解决后单独进行。

## 13.1 首先建立可重复 Benchmark

建议至少包含以下基准：

| Benchmark | 目标 |
|---|---|
| SSE 16 B 文本 | 小 Token 固定分配成本 |
| SSE 256 B 文本 | 常规消息增量 |
| SSE 4 KiB 文本 | 大段文本编码及刷新 |
| SSE 64 KiB 文本 | 常规工作水位 |
| SSE 接近 256 KiB | 极限内存和转义成本 |
| SSE 大量控制字符 | JSON 转义膨胀 |
| JSON 单字节增量 | 几何扩容和累计复制 |
| Parallel Budget | 原子计数器竞争 |
| H2 持续输出 | Deadline、Flush 和协议调度成本 |
| 并发取消 | 协程退出和字节额度回收 |

重点记录：

- `ns/op`
- `B/op`
- `allocs/op`
- CPU Profile
- Heap Profile
- Goroutine Profile
- Mutex 和 Block Profile
- GC CPU 占比
- P99 写入时间
- P99 取消传播时间

## 13.2 优化实施顺序

1. 减少两个 `wire` 临时对象的逃逸。
2. 评估固定元数据预编码。
3. 测量小帧缓冲复用的实际收益。
4. 分析 G06 两遍 JSON 处理成本。
5. 分析高并发下 Budget CAS 的竞争程度。
6. 测量 HTTP/2 逐事件 Deadline 更新和 Flush 的成本。
7. 最后再独立实验完整事件聚合。

仓库设计已经允许后续实验 5 ms 或 4 KiB 的完整事件聚合窗口。当前 G07 基线要求逐事件刷新，应保持这一基线作为性能对照。

暂不建议：

- 为每个 SSE 流增加独立发送协程。
- 为每流预分配 256 KiB。
- 引入无限容量事件队列。
- 无条件池化最大输出数组。
- 为追求吞吐而隐藏 Flush 错误。
- 在未测量之前替换当前同步背压模型。

---

# 最终结论

## **BLOCK**

**G07 当前尚不具备进入 G08 主链路集成的条件。**

当前实现具备良好的基础，包括单写者、同步背压、严格提交边界、异常终点保护、按字节限制输出和真实 HTTP/2 单流流控测试。

阻塞原因集中在三处：

1. HTTP/2 整连接写阻塞缺少独立的有界回收保障。
2. 共享输出预算耗尽可能破坏 V20 的错误终止事件交付。
3. 取消竞争可能导致 `ReadStream` 丢弃上游执行和费用证据。

修复这些问题并补齐对应的确定性回归测试后，可以重新评估 G08 集成条件。当前没有必要等待 G13 实现，也没有必要先完成大规模性能优化。

本轮仅完成只读审查，未修改任何仓库文件，未替开发者登记验收。
````

</details>

## 附录 B · 文件校验与历史变更

修前八文件的原始 SHA-256 清单如下。

```text
c528b2d1a60ce1bad198f4cfd6aec025a402696d1f705b997c696e1e2db6bf4f  internal/stream/buffer.go
cb7055062a4ca0cf2a8e5672f941da724695beecd633058e8855b219af8b9314  internal/stream/http.go
f33452a2fce9556cc3156d23125a55b7f266422b1f6449f6201066debb620d95  internal/stream/http_test.go
c0aad421252e55bfcbb34902c6e4a91cc7977c442d23339529f3ff1632080ee8  internal/stream/limits_test.go
ae6e4e3a12e645a673f9f891d2056bce7133c4f1fc6126be8e7030f1a96de68e  internal/stream/sink.go
4d6f0f1e3d63309f96f0b6056711e8be4e03fc35eb85be68e10b7bdd5002d530  internal/stream/sink_test.go
d42b34e410c3ab8d3d01bfc553fad9a258981f0e5f7431be0ca20381a3b91c81  internal/stream/wire.go
65081e365892ec5af8332a060fedd5eb04ec7cc3fe219d52379e98fdf2c97ceb  internal/stream/wire_test.go
```

当前被审查文件、关联实现及报告的 SHA-256 清单如下。

```text
fa41378911e86d8db75335a10dbfa9bb2dc58a25c891aa18945326302e21b7ee  internal/stream/bench_test.go
74282cdfd9be37be2422ae97c90673e87c8d8b4e7ddb30582bd0f2f634496d4f  internal/stream/buffer.go
0b0dcca9739638c001d79c4c5b1f8123ee3f6684e1f8bd0a134460cdc43c7b74  internal/stream/cancel_test.go
3858d453a732f85e8bcbf7c1c117b6016ca3782eb485d3b577946787df1b84f4  internal/stream/http.go
b56226e9c249f236030ed6f5cc2b7ae62dd45dba7b2a82b78e3e7cb0cce1313b  internal/stream/http_test.go
c0aad421252e55bfcbb34902c6e4a91cc7977c442d23339529f3ff1632080ee8  internal/stream/limits_test.go
73be7e463476b316f2a7a7c1769a99ea16c801457ece0720a176805e62f74db9  internal/stream/sink.go
4d6f0f1e3d63309f96f0b6056711e8be4e03fc35eb85be68e10b7bdd5002d530  internal/stream/sink_test.go
2874a102d6638506efae205f51745a1554fa893e7f24a29429c17742610c0743  internal/stream/stall_test.go
76f1dcfe47778ae41706c3dde64bfe1b25ee9d4f04958d7570ab6206dfca93f4  internal/stream/terminal_test.go
b25a9b6d92b47c555581297440dacf580fa6f74706d80cba479be2d15eb3e422  internal/stream/wire.go
65081e365892ec5af8332a060fedd5eb04ec7cc3fe219d52379e98fdf2c97ceb  internal/stream/wire_test.go
a3b3b4c348c6a4616b02ef30b6d6d24c875735fb730c41276ec25e20f262a0d1  testdata/stream/evidence_test.go
7dec3ebc5b7f76b674afdffbfdcec7032b2e8b752058ab42027245fe2d160916  internal/ports/resume.go
6653236a0663a7040e4d03bf26364c3b80f975849aa8b8b5c1fe498c4301f413  internal/access/tcp/server.go
837a10840c2dad60efac8ddc37b6f31ef0c21cfe669925c4fa7f1869f32857bd  internal/provider/openai/receipt.go
4628ceef1614e47f1e6e04feb1c2c50b8884d323086891c4351e6c91b2f9c806  reports/G07.md
8010d4f3749895e0bb42fb898206fcb443a570010aabf1c6e4e87f9905f0be6d  reports/G07-fix.md
4c422f88d363078eb945451d91a4c497601a15d78edd23314ee45a843c1da35b  reports/G05-G07-regression.md
```

<details>
<summary>展开修前至当前五个已存在文件的逐行差异</summary>

仅用于核查版本来源。由通过修前校验的八文件与当前同名文件在内存比较生成，使用零上下文。三个未变测试无差异，新增文件见上表。未在仓库应用任何变更。

```diff
--- a/internal/stream/buffer.go
+++ b/internal/stream/buffer.go
@@ -16,2 +16,3 @@
-	limit int64
-	used  atomic.Int64
+	limit   int64
+	charged atomic.Int64
+	used    atomic.Int64
@@ -21 +22,7 @@
-func (b *Budget) Used() int64       { return b.used.Load() }
+
+// Used reports the capacity of live backing arrays.
+func (b *Budget) Used() int64 { return b.used.Load() }
+
+// Charged also includes the unallocated terminal credit of idle committed
+// streams. Only this counter governs admission.
+func (b *Budget) Charged() int64 { return b.charged.Load() }
@@ -23,0 +31,3 @@
+	if n == 0 {
+		return true
+	}
@@ -25 +35 @@
-		used := b.used.Load()
+		used := b.charged.Load()
@@ -29 +39 @@
-		if b.used.CompareAndSwap(used, used+int64(n)) {
+		if b.charged.CompareAndSwap(used, used+int64(n)) {
@@ -38,0 +49 @@
+	credit int // idle SSE only, never held alongside an array
@@ -41 +52,5 @@
-func (b *buffer) release() {
+func (b *buffer) release() { b.drop(0) }
+
+// Transfer part of the outgoing frame's charge to the idle stream without
+// opening an admission window for a competing stream.
+func (b *buffer) drop(keep int) {
@@ -44 +59 @@
-	if n != 0 {
+	if n > 0 {
@@ -46,0 +62,4 @@
+	if give := n + b.credit - keep; give != 0 {
+		b.budget.charged.Add(-int64(give))
+	}
+	b.credit = keep
@@ -49,7 +68,5 @@
-// Count before allocating. The second pass appends directly to the charged
-// array, including JSON escapes. SSE has one append per frame, while a JSON
-// response grows geometrically without re-encoding earlier deltas.
-func (b *buffer) encode(build func(*wire)) error {
-	var measure wire
-	build(&measure)
-	if measure.size > b.limit-len(b.data) {
+// The caller measures the exact encoded size before requesting capacity.
+// SSE starts each frame with no array. JSON grows geometrically, charging
+// both arrays until the copy completes.
+func (b *buffer) grow(size int) error {
+	if size > b.limit-len(b.data) {
@@ -58,12 +75,3 @@
-	need := len(b.data) + measure.size
-	if need > cap(b.data) {
-		n := max(need, min(2*cap(b.data), b.limit))
-		if !b.budget.take(n) {
-			// Repeated exact-size growth under pressure would copy the
-			// entire JSON response again for each one-byte delta.
-			return ErrBudget
-		}
-		next := make([]byte, len(b.data), n)
-		copy(next, b.data)
-		b.release()
-		b.data = next
+	need := len(b.data) + size
+	if need <= cap(b.data) {
+		return nil
@@ -71,3 +79,10 @@
-	dst := wire{data: b.data}
-	build(&dst)
-	b.data = dst.data
+	n := max(need, b.credit, min(2*cap(b.data), b.limit))
+	if !b.budget.take(n - b.credit) {
+		return ErrBudget
+	}
+	b.credit = 0
+	b.budget.used.Add(int64(n))
+	next := make([]byte, len(b.data), n)
+	copy(next, b.data)
+	b.release()
+	b.data = next
--- a/internal/stream/http.go
+++ b/internal/stream/http.go
@@ -35,0 +36,24 @@
+// Mirror ResponseController capability discovery without actually
+// flushing: a probe would implicitly commit 200. Bound malformed unwrap chains.
+func supportsIO(w http.ResponseWriter) bool {
+	var flush, deadline bool
+	for range 64 {
+		if _, ok := w.(interface{ SetWriteDeadline(time.Time) error }); ok {
+			deadline = true
+		}
+		switch w.(type) {
+		case interface{ FlushError() error }, http.Flusher:
+			flush = true
+		}
+		if flush && deadline {
+			return true
+		}
+		v, ok := w.(interface{ Unwrap() http.ResponseWriter })
+		if !ok {
+			return false
+		}
+		w = v.Unwrap()
+	}
+	return false
+}
+
@@ -57,0 +82,3 @@
+	if !s.Committed() && !supportsIO(s.writer) {
+		return http.ErrNotSupported
+	}
@@ -64,0 +92,14 @@
+	s.ioMu.Lock()
+	s.writing = true
+	s.ioMu.Unlock()
+	defer func() {
+		s.ioMu.Lock()
+		s.writing = false
+		s.ioMu.Unlock()
+		if err == nil {
+			err = s.checkWrite(deadline)
+		}
+		if err == nil && !terminal {
+			err = s.controller.SetWriteDeadline(time.Time{})
+		}
+	}()
@@ -87,10 +128 @@
-	if err = s.controller.Flush(); err != nil {
-		return err
-	}
-	if err = s.checkWrite(deadline); err != nil {
-		return err
-	}
-	if !terminal {
-		return s.controller.SetWriteDeadline(time.Time{})
-	}
-	return nil
+	return s.controller.Flush()
--- a/internal/stream/http_test.go
+++ b/internal/stream/http_test.go
@@ -19,0 +20,8 @@
+	testHTTP2SlowStream(t, false)
+}
+
+func TestHTTP2CancelOneStream(t *testing.T) {
+	testHTTP2SlowStream(t, true)
+}
+
+func testHTTP2SlowStream(t *testing.T, clientCancel bool) {
@@ -35,0 +44,5 @@
+			if clientCancel {
+				// The cancellation must interrupt the write before the test
+				// deadline, independently of the per-frame timer.
+				c.WriteTimeout = 10 * time.Second
+			}
@@ -101,0 +115,5 @@
+	// Read beyond the first small event to prove the large write has
+	// actually started, then stop advancing this stream's DATA window.
+	if _, err := io.CopyN(io.Discard, slow.Body, 1024); err != nil {
+		t.Fatal(err)
+	}
@@ -102,0 +121,8 @@
+	if clientCancel {
+		select {
+		case <-done:
+			t.Fatal("slow stream ended before client cancellation")
+		default:
+		}
+		slow.Body.Close()
+	}
@@ -112 +138 @@
-	if budget.Used() != 0 {
+	if budget.Used() != 0 || budget.Charged() != 0 {
@@ -115,0 +142,56 @@
+
+func TestHTTP1CancelAfterFirst(t *testing.T) {
+	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
+	defer cancel()
+	budget := stream.NewBudget(4096)
+	result := make(chan bool, 1)
+	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
+		attempt, abort := context.WithCancel(ctx)
+		defer abort()
+		c := config(abort)
+		c.Budget = budget
+		s, err := stream.New(r.Context(), w, c)
+		if err != nil {
+			t.Error(err)
+			return
+		}
+		defer s.Close()
+		if err = s.Emit(text); err != nil {
+			t.Error(err)
+			return
+		}
+		select {
+		case <-r.Context().Done():
+			s.Close()
+			result <- attempt.Err() != nil && s.Committed() && budget.Charged() == 0 && s.Emit(end) != nil
+		case <-ctx.Done():
+			t.Error("HTTP/1 request was not canceled")
+		}
+	}))
+	defer server.Close()
+	req, err := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
+	if err != nil {
+		t.Fatal(err)
+	}
+	res, err := server.Client().Do(req)
+	if err != nil {
+		t.Fatal(err)
+	}
+	if res.ProtoMajor != 1 || len(res.TLS.VerifiedChains) == 0 {
+		res.Body.Close()
+		t.Fatal("expected verified HTTP/1.1")
+	}
+	_, err = io.CopyN(io.Discard, res.Body, 1)
+	res.Body.Close()
+	if err != nil {
+		t.Fatal(err)
+	}
+	select {
+	case ok := <-result:
+		if !ok {
+			t.Fatal("failed to release HTTP/1.1 stream")
+		}
+	case <-ctx.Done():
+		t.Fatal("handler did not return")
+	}
+}
--- a/internal/stream/sink.go
+++ b/internal/stream/sink.go
@@ -8,0 +9 @@
+	"strconv"
@@ -46,7 +47,15 @@
-	id, model string
-	created   int64
-	stream    bool
-	seq       domain.Sequence
-	usage     domain.Usage
-	hasUsage  bool
-	buf       buffer
+	// Only deadline control may overlap blocked I/O. The response writer
+	// remains owned by Emit. Close joins the request cancellation callback.
+	ioMu    sync.Mutex
+	writing bool
+	unwatch func() bool
+	drained chan struct{}
+
+	id, model    string
+	created      string
+	stream       bool
+	seq          domain.Sequence
+	usage        domain.Usage
+	hasUsage     bool
+	jsonFinished bool
+	buf          buffer
@@ -58 +67,3 @@
-// including when the upstream reader returns without a terminal event.
+// including when the upstream reader returns without a terminal event. Like
+// net/http, the underlying writer must allow a per-request deadline to be
+// advanced during blocked I/O. Wrappers should delegate it via Unwrap.
@@ -80 +91 @@
-		id: id, model: c.Model, created: c.Clock.Now().Unix(), stream: c.Stream,
+		id: id, model: c.Model, created: strconv.FormatInt(c.Clock.Now().Unix(), 10), stream: c.Stream,
@@ -89 +99,0 @@
-	defer s.mu.Unlock()
@@ -90,0 +101,5 @@
+	done := s.drained
+	s.unlock()
+	if done != nil {
+		<-done
+	}
@@ -93,0 +109,35 @@
+// Register once, on first use, under mu. Never hold ioMu while waiting
+// for the writer to release mu.
+func (s *Sink) watchCancel() {
+	s.drained = make(chan struct{})
+	s.unwatch = context.AfterFunc(s.ctx, func() {
+		defer close(s.drained)
+		s.ioMu.Lock()
+		if s.writing {
+			// Expire only this response. If the transport rejects a deadline
+			// change, the original bounded write deadline remains in force.
+			_ = s.controller.SetWriteDeadline(time.Now().Add(-time.Nanosecond))
+		}
+		s.ioMu.Unlock()
+
+		s.mu.Lock()
+		s.stop(true)
+		s.unlock()
+	})
+}
+
+// A sealed Sink may still be writing its single error event. Release
+// all resources at the end of that operation, never before it.
+func (s *Sink) unlock() {
+	if s.closed {
+		s.buf.release()
+		if s.unwatch != nil {
+			if s.unwatch() {
+				close(s.drained)
+			}
+			s.unwatch = nil
+		}
+	}
+	s.mu.Unlock()
+}
+
@@ -99 +148,0 @@
-	s.buf.release()
@@ -108,0 +158,3 @@
+		if err := s.ctx.Err(); err != nil {
+			return err
+		}
@@ -111,4 +163 @@
-	defer s.mu.Unlock()
-	if s.closed {
-		return io.ErrClosedPipe
-	}
+	defer s.unlock()
@@ -117,0 +167,3 @@
+	}
+	if s.closed {
+		return io.ErrClosedPipe
@@ -153,4 +205,9 @@
-			return nil
-		}
-	}
-
+			if !s.jsonFinished {
+				return nil
+			}
+		}
+	}
+
+	if s.drained == nil && s.ctx.Done() != nil {
+		s.watchCancel()
+	}
--- a/internal/stream/wire.go
+++ b/internal/stream/wire.go
@@ -12,2 +12,3 @@
-	data []byte
-	size int
+	data  []byte
+	size  int
+	plain bool // all variable strings in this measured event need no escaping
@@ -17 +18,8 @@
-	w.size += len(v)
+	if w.data == nil {
+		w.size += len(v)
+		return
+	}
+	w.data = append(w.data, v...)
+}
+
+func (w *wire) number(n int64) {
@@ -19,5 +27,3 @@
-		w.data = append(w.data, v...)
-	}
-}
-
-func (w *wire) number(n int64) {
+		w.data = strconv.AppendInt(w.data, n, 10)
+		return
+	}
@@ -25 +31 @@
-	w.raw(string(strconv.AppendInt(digits[:0], n, 10)))
+	w.size += len(strconv.AppendInt(digits[:0], n, 10))
@@ -30,0 +37,7 @@
+	// Only the very same event is emitted after measurement, under Sink.mu.
+	if w.data == nil {
+		w.size += len(v)
+	} else if w.plain {
+		w.raw(v)
+		return
+	}
@@ -38 +51 @@
-		w.raw(v[start:i])
+		var short byte
@@ -40,4 +53,2 @@
-		case '"':
-			w.raw(`\"`)
-		case '\\':
-			w.raw(`\\`)
+		case '"', '\\':
+			short = c
@@ -45 +56 @@
-			w.raw(`\n`)
+			short = 'n'
@@ -47 +58 @@
-			w.raw(`\r`)
+			short = 'r'
@@ -49,5 +60,17 @@
-			w.raw(`\t`)
-		default:
-			w.raw(`\u00`)
-			w.raw(hex[c>>4 : c>>4+1])
-			w.raw(hex[c&15 : c&15+1])
+			short = 't'
+		}
+		if w.data == nil {
+			w.plain = false
+			// The input byte was counted above. Add only the expansion.
+			if short != 0 {
+				w.size++
+			} else {
+				w.size += 5
+			}
+			continue
+		}
+		w.data = append(w.data, v[start:i]...)
+		if short != 0 {
+			w.data = append(w.data, '\\', short)
+		} else {
+			w.data = append(w.data, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
@@ -57 +80,3 @@
-	w.raw(v[start:])
+	if w.data != nil {
+		w.data = append(w.data, v[start:]...)
+	}
@@ -68 +93 @@
-	w.number(s.created)
+	w.raw(s.created)
@@ -83,0 +109,48 @@
+const (
+	doneFrame   = "data: [DONE]\n\n"
+	faultPrefix = "event: error\ndata: " + `{"error":{"type":"upstream_error","code":"upstream_interrupted","message":"上游响应中断","request_id":"`
+	faultSuffix = "\"}}\n\n"
+	// New accepts only canonical 36-byte request UUIDs.
+	terminalBytes = max(len(doneFrame), len(faultPrefix)+36+len(faultSuffix))
+)
+
+func (w *wire) event(s *Sink, e domain.Event) {
+	switch e.Kind {
+	case domain.End:
+		w.raw(doneFrame)
+	case domain.Fault:
+		w.raw(faultPrefix)
+		w.raw(s.id)
+		w.raw(faultSuffix)
+	default:
+		w.raw("data: ")
+		w.prefix(s)
+		if e.Kind == domain.UsageEvent {
+			w.raw("]")
+			w.usage(e.Usage)
+		} else {
+			w.raw(`{"index":0,"delta":{`)
+			first := !s.Committed()
+			if first {
+				w.raw(`"role":"assistant"`)
+			}
+			if e.Kind == domain.TextDelta {
+				if first {
+					w.raw(",")
+				}
+				w.raw(`"content":"`)
+				w.content(e.Text)
+				w.raw(`"},"finish_reason":null`)
+			} else {
+				w.raw(`},"finish_reason":"`)
+				w.raw(string(e.FinishReason))
+				w.raw(`"`)
+			}
+			w.raw("}]")
+		}
+		w.raw("}\n\n")
+	}
+}
+
+// Only one frame is live at a time. The first charge covers both the frame
+// and its future replacement by either terminal event, even at the hard cap.
@@ -85,39 +158,3 @@
-	err := s.buf.encode(func(w *wire) {
-		switch e.Kind {
-		case domain.End:
-			w.raw("data: [DONE]\n\n")
-		case domain.Fault:
-			w.raw("event: error\ndata: ")
-			w.raw(`{"error":{"type":"upstream_error","code":"upstream_interrupted","message":"上游响应中断","request_id":"`)
-			w.raw(s.id)
-			w.raw("\"}}\n\n")
-		default:
-			w.raw("data: ")
-			w.prefix(s)
-			if e.Kind == domain.UsageEvent {
-				w.raw("]")
-				w.usage(e.Usage)
-			} else {
-				w.raw(`{"index":0,"delta":{`)
-				first := !s.Committed()
-				if first {
-					w.raw(`"role":"assistant"`)
-				}
-				if e.Kind == domain.TextDelta {
-					if first {
-						w.raw(",")
-					}
-					w.raw(`"content":"`)
-					w.content(e.Text)
-					w.raw(`"},"finish_reason":null`)
-				} else {
-					w.raw(`},"finish_reason":"`)
-					w.raw(string(e.FinishReason))
-					w.raw(`"`)
-				}
-				w.raw("}]")
-			}
-			w.raw("}\n\n")
-		}
-	})
-	if err != nil {
+	measure := wire{plain: true}
+	measure.event(s, e)
+	if err := s.buf.grow(max(measure.size, terminalBytes)); err != nil {
@@ -126,2 +163,36 @@
-	defer s.buf.release()
-	return s.write(e.Kind == domain.Fault || e.Kind == domain.End)
+	dst := wire{data: s.buf.data, plain: measure.plain}
+	dst.event(s, e)
+	s.buf.data = dst.data
+	terminal := e.Kind == domain.Fault || e.Kind == domain.End
+	if err := s.write(terminal); err != nil {
+		return err
+	}
+	if !terminal {
+		s.buf.drop(terminalBytes)
+	}
+	return nil
+}
+
+func (w *wire) jsonPart(s *Sink, e domain.Event) {
+	first := len(s.buf.data) == 0
+	if first {
+		w.prefix(s)
+		w.raw(`{"index":0,"message":{"role":"assistant","content":"`)
+	}
+	switch e.Kind {
+	case domain.TextDelta:
+		w.content(e.Text)
+	case domain.Finish:
+		w.raw(`"},"finish_reason":"`)
+		w.raw(string(e.FinishReason))
+		w.raw(`"}]`)
+	case domain.End:
+		w.jsonTail(s)
+	}
+}
+
+func (w *wire) jsonTail(s *Sink) {
+	if s.hasUsage {
+		w.usage(s.usage)
+	}
+	w.raw("}")
@@ -132,21 +203,11 @@
-	first := len(s.buf.data) == 0
-	err := s.buf.encode(func(w *wire) {
-		if first {
-			w.prefix(s)
-			w.raw(`{"index":0,"message":{"role":"assistant","content":"`)
-		}
-		switch e.Kind {
-		case domain.TextDelta:
-			w.content(e.Text)
-		case domain.Finish:
-			w.raw(`"},"finish_reason":"`)
-			w.raw(string(e.FinishReason))
-			w.raw(`"}]`)
-		case domain.End:
-			if s.hasUsage {
-				w.usage(s.usage)
-			}
-			w.raw("}")
-		}
-	})
-	if err != nil || e.Kind != domain.End {
+	measure := wire{plain: true}
+	measure.jsonPart(s, e)
+	// End is offered only after persistence. Reserve the closing bytes on
+	// Finish and recheck on every later usage snapshot, before that barrier.
+	if e.Kind == domain.Finish {
+		s.jsonFinished = true
+	}
+	if s.jsonFinished && e.Kind != domain.End {
+		measure.jsonTail(s)
+	}
+	if err := s.buf.grow(measure.size); err != nil {
@@ -154,0 +216,6 @@
+	dst := wire{data: s.buf.data, plain: measure.plain}
+	dst.jsonPart(s, e)
+	s.buf.data = dst.data
+	if e.Kind != domain.End {
+		return nil
+	}
```

</details>

## 附录 C · 运行时跟踪复核

本机 Go 1.27.3、Python 3，从仓库根目录执行。只对既有测试二进制传入 Go 跟踪开关。数据经文件描述符流入 go tool trace，内存中按创建函数与 GoID 汇总，无需保存跟踪文件。组合组查看退出数，两个单项组每轮依次输出慢流退出、首快流开始和退出、次快流开始和退出、超时回调起点、首快流完全重叠和次快流在后的判定。单项末两列均应为 True。函数名和调试格式依赖本机 Go 版本。

<details>
<summary>展开只读跟踪命令</summary>

```bash
python3 - <<'PY'
import collections, os, re, socket, subprocess, sys

wrapper = """
import socket, subprocess, sys
a, b = socket.socketpair()
p = subprocess.Popen(sys.argv[1:] + ["-test.trace=/dev/fd/" + str(b.fileno())],
                     pass_fds=(b.fileno(),))
b.close()
with a.makefile("rb") as stream:
    data = stream.read()
a.close()
if p.wait():
    sys.exit(p.returncode)
subprocess.run(["go", "tool", "trace", "-d=parsed", "/dev/stdin"], input=data, check=True)
"""
pair = ["V21HTTP2FlowControl", "HTTP2CancelOneStream"]
all_five = pair + ["V21HTTP2ConnectionStall", "CancelBlockedIO", "CancelIdleAndDrain"]
for names in [all_five, pair[:1], pair[1:]]:
    cmd = ["go", "test", "-race", "-v", "-count=3", "-timeout=60s",
           "-exec", "python3 -c '" + wrapper.strip() + "'",
           "-run", "^Test(" + "|".join(names) + ")$", "./internal/stream/..."]
    s = subprocess.check_output(cmd, env=dict(os.environ, GOPROXY="off"), timeout=90).decode()
    assert len(re.findall(r"^--- PASS:", s, re.M)) == 3 * len(names)
    print(names)
    starts, last = {}, {}
    pat = (r'StateTransition Time=(\d+) GoID=(\d+) (\w+)->(\w+) Reason="[^\n]*"\n'
           r'(?:TransitionStack=\n\t(\S+) @ )?')
    for t, g, old, new, fn in re.findall(pat, s):
        if old == "NotExist":
            starts[g] = (int(t), fn)
        last[g] = (int(t), new)
    groups = collections.defaultdict(list)
    for g, (t, fn) in starts.items():
        if "/stream" in fn or "http2." in fn:
            groups[fn].append(g)
    for fn, ids in sorted(groups.items()):
        n = sum(last[g][1] == "NotExist" for g in ids)
        print(fn, len(ids), n)
    hs = sorted((starts[g][0], last[g][0]) for fn, ids in groups.items()
                if fn.endswith(".runHandler") for g in ids if last[g][1] == "NotExist")
    assert len(hs) == (21 if len(names) == 5 else 9)
    if len(names) == 1:
        for k in range(0, 9, 3):
            (a,b), (c,d), (e,f) = hs[k:k+3]
            timers = [(t-a)/1e6 for t, fn in starts.values() if "onWriteTimeout" in fn and a <= t <= b]
            print([round((x-a)/1e6,3) for x in (b,c,d,e,f)], timers, a<c<d<b, b<e)
PY
```

</details>
