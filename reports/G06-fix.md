# G06 · 模型供应商适配器缺陷修复

**READY_FOR_REGRESSION** · 2026-12-19，M1。G06 可参加受控联合回归。专项评审没有确认 P0，已复现并修复 3 项 P1 和 2 项 P2。联合评审全文缺失，无法确认跨模块全部 P0、P1 已关闭。未执行 accept，未开发 G08、G12。

## 1. 修复基线和资料边界

- 分支 `main`，HEAD `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6`。起始 `git status --short` 有 23 个已修改文件及 5 个未跟踪条目。后者是 internal/provider、internal/stream、reports/G06.md、reports/G07.md、testdata/openai。G06 原实现未提交，不能直接以 HEAD 作为回退副本。
- 起始 provider 文件按相对路径排序逐个执行 shasum -a 256，再对清单取 SHA-256，得到 `7bc5224b123466dcbedf672c1360d0397e0f5f227726287197ed85d31ac746bd`。修复前已保留本机临时副本。工作期间其他任务继续更新 store、pricing、stream、migrations、测试和报告，全部保留。
- Apple M2，darwin/arm64，Go 1.27.3，CGO_ENABLED=1。模块最低 Go 1.26.0，已另用本机该版本复跑。仅用标准库、仓库依赖、合成向量、回环 HTTP 和 G03 固定种子 31。
- 已阅读 AGENTS、README、architecture、routing、api、ledger、OpenAPI、G06/G08、acceptance.csv 和 [原开发报告](G06.md)，核对 ledger.sql 及实现。仓库没有 reviews/G06-review.md，采用本会话上一轮 G06 专项评审全文。仓库、本次附件和本会话均无 reviews/G05-G07-joint-review.md 全文。只参考并行出现的 [G05 修复报告](G05-fix.md) 与 [G07 修复报告](G07-fix.md) 的明确交叉引用。未推断其余编号、分级或授权。
- 变更仅限 internal/provider 的 3 个包和本报告。httpclient 仅新增测试，原 Transport 配置未改。未修改任何公共接口、数据库、API、模块文件、Makefile、进度或其他卡代码。未提交、推送或发布。

## 2. 问题修复矩阵

源码位置均为修复后行号。测试用例在下文按命令分组。专项评审没有确认 P3。

| 原编号与等级 | 函数及根因 | 修复前复现 | 方案及修复后测试 | 剩余边界 | 状态 |
|---|---|---|---|---|---|
| G06-P1-001 · P1 | [Open](../internal/provider/openai/adapter.go#L142)、[Next / fail](../internal/provider/openai/stream.go#L65) 按交付进度写证据，取消清空队列，ReadStream 还可能只返回 Context 错误 | 是，已读完整 JSON 被标 PossiblySent，同帧 SSE 已执行，两者用量均为 nil | [acceptFrame / Receipt](../internal/provider/openai/receipt.go#L33) 先校验整帧顺序再记录证据，独立保存终点和类型化失败。TestCancellationKeepsDecodedEvidence、TestReceiptSurvivesReadStream、TestReceiptAtCancellationBoundary 通过 | 上层须读原流快照，公共消费函数未改 | FIXED |
| G06-P1-002 · P1 | [decode](../internal/provider/openai/decode.go#L59) 仅校验单个数字组合和相等性，丢失最终确认语义 | 是，5→3、5→0 或改变输入总量仍有两次快照和一个成功 End | [acceptFrame](../internal/provider/openai/receipt.go#L52) 拒绝矛盾，保留前值。重复快照只更新确认事实。TestContradictoryUsage、TestUsageFinality 通过 | 仅覆盖固定输入、累计输出的文本 Chat，价格仍由上层判断 | FIXED |
| G06-P1-003 · P1 | [Reader.Next / parse](../internal/provider/sseparse/reader.go#L50) 把带 BOM 的首个 data 当作未知字段 | 是，首段正文 0，End 1，无错误 | 仅在字节流起点剥离一次 BOM。TestBOMFirstDelta、TestBOMBoundaries 和首帧错误事件通过 | 保留正文内 U+FEFF，支持 LF、CRLF | FIXED |
| G06-P2-001 · P2 | [Reader.frame](../internal/provider/sseparse/reader.go#L76) 在返回大数组时归还配额，Open 在返回缓存结果时归还 JSON 槽 | 是，仅留 1 个空槽时两帧都能取得。32 个未消费 JSON 后第 33 次仍到站 | [Event.Release](../internal/provider/sseparse/reader.go#L35) 在解码后归还，大帧异常路径也释放。[releaseJSON](../internal/provider/openai/stream.go#L56) 在 Close 或取消时释放。TestExpansionLifetime、TestBufferedJSONSlots 通过 | 配额约束受管缓冲，进程总堆还包括解码对象和下游 | FIXED |
| G06-P2-002 · P2 | [Open / readJSON](../internal/provider/openai/adapter.go#L142) 的响应头超时未覆盖部分 JSON 正文 | 是，父期限 27 秒先到，上游已发成功头和部分正文 | 出站普通请求增加独立期限，默认 25 秒，受父请求、Lease 及总期限约束。TestJSONFirstEventTimeout 默认值和短期限均通过 | 该值覆盖整个普通 JSON 交换，按部署延迟配置 | FIXED |

### 联合评审关联与未授权工作

| 可核对的引用 | G06 处理 | 归属和状态 |
|---|---|---|
| JR-01 用量终值 | 关联 G06-P1-002，早期快照与末尾同值确认可区分 | G06 部分 FIXED。公共终值表达和其他模块验收 DEFERRED |
| G07-P1-003 / JR-02 取消和终结顺序 | 关联 G06-P1-001，原流保留已确认完成、请求号和 Next 失败 | G06 部分 FIXED。[ports.ReadStream 第 45–52 行](../internal/ports/resume.go#L45) 在竞态下仍可能仅返回 ctx.Err()，直接修改 G02 受权限限制，BLOCKED |
| JR-03、JR-06、JR-08 | G06 保留上游标识、最近一致快照和终点。入库、冲突拒绝和交付补记分别由 G05 与后续调用方处理 | 跨模块持久化核对 DEFERRED。JR-04、JR-05、JR-07、JR-09、JR-10 仅见其他卡的引用，未在 G06 声称修复 |

若要求所有供应商通过统一端口读取这些事实，最小公共变更是由 G02 增加可选的只读快照能力，并在 ReadStream 同时遇到 Next 失败和取消时保留两种错误。涉及 G02、G06、G07、G08，后续 G12 也需遵循。当前无需变更现有 Stream、Adapter、Ledger 签名即可验证 G06。

## 3. 回归及实际物理接收

以下 V 用例均由第 4 节全包 Race 命令及 50 轮重点命令执行，退出码均为 0。每次接收以本机 HTTP Handler 在读取正文前的独立计数为准。测试没有真实模型生成。未创建 PG 请求、尝试或分录，冻结和实扣不适用。

| 验收项 | 场景及测试位置 | 单轮证据 | 结果 |
|---|---|---|---|
| V16 | [TestV16SnapshotsWaitForDone](../internal/provider/openai/adapter_test.go#L63)、[TestV16BlockedReader](../internal/provider/openai/stream_test.go#L17) | HTTP 接收 1，中文字符跨写、空 choices、角色空帧、合并事件。累计 4→5→5 只交付 4、5，屏障放行后一个 End。另有内存管道与虚拟时钟验证 Finish 后尚未结束 | PASS |
| V17 | [TestV17Redirect](../internal/provider/httpclient/client_test.go#L17)、[TestV17ReusedConnectionLost](../internal/provider/openai/http_test.go#L23) | 307/308 每例原站 1、目标站 0。预热与故障两个操作共接收 2，GotConn 2、复用 1，无第三次请求。故障为 PossiblySent / CostUnknown | PASS |
| V18 | [TestV18Interrupted](../internal/provider/openai/adapter_test.go#L119) | 两例各接收 1，End 均为 0。用量前断开为 nil，有用量但缺 DONE 保留总量 5，均 Executed / CostUnknown，金额 nil | PASS |

- [Receipt 回归](../internal/provider/openai/receipt_test.go#L127) 每个独立样本接收 1 次。覆盖读前取消、正文后取消、下游短写、终点回调取消、Next 返回后消费前取消、同帧正文与费用、异常 JSON、上游错误、超大事件及缺失用量。快照深拷贝，不含正文。未完成或缺失最终证据的样本用 ClassifyBilling 验证 PENDING，无确认金额。
- [Transport 取消](../internal/provider/httpclient/cancel_test.go#L43) 仅在测试中把连接上限设为 1，持有者接收 1，排队取消的请求接收 0。上传中在真实 TCP 连接上限制写入前缀，等待响应头时由服务端屏障控制，这两例各接收 1，取消均退出并保留费用未知。
- [等待最终用量时取消](../internal/provider/openai/receipt_test.go#L286) 同一 Adapter 两个并发请求共接收 2，第一路 Finish 后上游收到取消，第二路随后正常 End。现有 TestCancelAndClose 覆盖等待首段内容时父 Context、Next Context 和重复 Close。
- [Body 和容量回归](../internal/provider/openai/progress_test.go#L18) 上游不发 HTTP EOF 时，正常 DONE、异常事件、错误媒体类型和 503 每例各接收 1，服务端均观察到关闭。JSON 满槽时第 33 次在本地拒绝，物理计数仍为 32，重复关闭一个流后再申请成功，累计 33。大帧测试预占 255 个槽，验证最后一槽在解码前保持、重复释放只归还一次、读错和跳过均不泄漏。
- TestStatusIsNotCostProof 的 429、503、500、401 各接收 1，均无法证明免单。TestLoopbackProvider 使用 G03 的 7 个场景，每例接收 1。TestWireRequest 检查固定物理模型、输出上限、流式 include_usage、凭证替换及幂等头隔离。

## 4. 命令与退出码

默认设置 `GOPROXY=off GOTOOLCHAIN=local`。起始 git status --short、git branch --show-current、git rev-parse HEAD、git log --oneline -15、python3 tools/plan.py check 和 status 均退出 0。日志有 8 条提交。计划为 20 卡、57 场景、2 项人工验收，仅 G01、G02 已验收。

| 实际命令 | 退出码与结果 |
|---|---|
| `go test -count=1 ./internal/provider/...` | 原有 3 包基线 0 |
| `go test -count=1 -run 'Test(CancellationKeepsDecodedEvidence\|ContradictoryUsage\|BOMFirstDelta)' ./internal/provider/openai` | 首次 1，复现三项 P1，修复后 0 |
| `go test -count=1 -run 'Test(ExpansionLifetime\|BOMBoundaries)' ./internal/provider/sseparse` | 首次 1，大帧配额提前释放，修复后纳入全包 0 |
| `go test -count=1 -run '^TestJSONFirstEventTimeout$' ./internal/provider/openai` | 首次 1，27 秒父期限到。默认值复跑 0，用时约 25 秒。持久回归用 250 ms 配置和独立 5 秒保护 |
| `go test -count=1 -run '^TestBufferedJSONSlots$' ./internal/provider/openai` | 首次 1，满槽后仍出站。修复后纳入全包 0 |
| `go test -run '^TestReceiptAtCancellationBoundary$' ./internal/provider/openai` | 增补类型化失败字段前编译退出 1，Receipt 缺 Failure，补齐后纳入重点回归 0 |
| `go vet ./internal/provider/...` | 0 |
| `go test -race -count=3 ./internal/provider/...` | 0，3 个包分别失败 0/3 |
| `go test -race -count=1 -cover ./internal/provider/...` | 0，httpclient 85.7%，openai 90.4%，sseparse 100.0% 语句覆盖率 |
| `go test -race -count=1 -run '^TestHTTPSWithH2CapablePeer$' -v ./internal/provider/httpclient` | 0，校验证书链，HTTP/1.1，ALPN 为空，物理接收 1 |
| `GOTOOLCHAIN=go1.26.0 go test -race -count=1 ./internal/provider/...` | 0，3 包通过 |
| `go test -race -count=1 ./internal/domain ./internal/ports/... ./internal/testprovider/... ./internal/pricing/... ./internal/store/... ./internal/stream/...` | 0，7 包单测通过，无 PG 联调 |
| `python3 tools/plan.py check`、`python3 tools/plan.py status`、`git diff --check`、`git status --short` | 各 0。普通 diff 不含未跟踪实现，另用独立临时索引和对象目录对 internal/provider 与本报告运行 `git diff --cached --check`，退出 0，未改真实暂存区 |

以下重点命令退出 0，各选中用例失败 0/50，覆盖取消、终点、异常、接收计数和配额释放。

```bash
go test -race -timeout=2m -count=50 -run 'Test(Cancel|Receipt|BufferedJSON|ReleaseBody|UsageFinality|ContradictoryUsage|BOM|LoopbackProvider|V1|ExpansionLifetime|StatusIsNotCostProof|HTTPSWithH2CapablePeer)' ./internal/provider/...
```

## 5. 性能对照

原包没有 Benchmark。本次增加 [BenchmarkFrame](../internal/provider/sseparse/lifetime_test.go#L70) 和 [BenchmarkValidate](../internal/provider/openai/validate_test.go#L44)。原始源码临时副本和最终实现各执行下列命令，均退出 0。基线使用相同输入，省略当时没有的 Event.Release。记录三轮中位 ns/op 及分配范围，不使用 Race。

```bash
go test -mod=readonly -run '^$' -bench '^Benchmark(Frame|Validate)$' -benchmem -benchtime=250ms -count=3 ./internal/provider/sseparse ./internal/provider/openai
```

| 范围 | 修复前 ns/op、B/op、allocs/op | 修复后 ns/op、B/op、allocs/op |
|---|---|---|
| 78 字节单行帧 | 98.27，240，2 | 84.74，80，1 |
| 65,536 字节 data 加分隔符 | 25,848，389120–389121，6 | 25,396，385040–385041，6 |
| 3 KiB 中文消息 Validate | 10,197，3620–3622，5 | 1,674，0，0 |

[Validate](../internal/provider/openai/adapter.go#L75) 先计算保守转义上界，近限请求仍精确编码，实际发送始终检查最终长度。TestValidateMatchesEncodedLimit 验证带转义和不带转义的边界。SSE 给首行预留分隔符并复用领域队列。保留响应的重复键、Unicode 和类型检查。测量仅代表分帧和本地校验，未测整体吞吐、CPU、RSS 或生产容量。

## 6. 交接、风险与回退

- 一次授权仅调用一次 Open。仍使用每部署复用的 HTTP/1.1 Transport、单次 RoundTrip、正 ContentLength、无 GetBody、无入站幂等头、无 SDK、无自动跳转。连接及 TLS 分别 3 秒，响应头 25 秒，空闲 30 秒，每主机空闲 16，未调大池。未限制活跃连接总数，后续准入层要控制并发。当前测试未见单次 Open 隐式重放。调用方主动重复 Open、代理或外部重放风险仍存在，必须由唯一的 BeginSend 获权者执行。关闭时调用 CloseIdleConnections。
- 保留原始流，使用 `source, ok := s.(openai.ReceiptStream)` 并检查 ok 后取得只读能力。Open 成功后、消费 End 时以及 ReadStream 返回后均可读取 Receipt()。在取消前已验证的完整 JSON 或有效 Finish 加 DONE 保持 Complete。先取消且未确认终点时不得补 End。下游错误独立处理。若没有该能力，不能凭最后一个事件推断最终费用。
- UsageFinal 仅表示协议终点已确认，并有同帧或 Finish 后的有效用量。`Receipt.Evidence.Usage` 只表示已观察的累计值。不得把中间值、冲突、取消或缺失转为零费用。Adapter 不定价，不写账。由 Engine 结合绑定价目和可信计费维度决定是否提供 VerifiedUsage 和金额，证据不足保留 PENDING。仅允许两维价目能表达的模型。
- 仍需按 G02、G05、G07 分工核对公共消费错误、请求号持久化、终态与投递分离、唯一终结、独立清理 Context 和写成功终点前持久化。本轮未跑 PG 实库、真实供应商、G08 H2 端到端、出站 H2 GOAWAY、H3、长稳压测或远程 CI。H2 出站当前禁用。G08 仍等待 G03 至 G07 验收。
- 若出现额外物理接收、快照异常、终点错误或资源无法回收，停用对应部署，取消并排空请求。按供应商请求号及 Attempt 核对接收和账本，未知费用保留待核，禁止重发。保留脱敏证据。
- 本机临时目录 `/tmp/g06-baseline.DHmvwVJL` 有原 provider 树及 G06-fix.patch。补丁只含 12 个 G06 代码和测试文件，SHA-256 为 `90a2ab5710b5bc544b0e880c12085d6a0defe609f284906050a958e3b05f63c2`。已在副本正向检查及在仓库反向检查，各退出 0。临时目录可能被清理，长期回退请归档该差异。回退前先核对摘要并运行 `git apply --check -R -p1 /tmp/g06-baseline.DHmvwVJL/G06-fix.patch`，无冲突后按同参数去掉 --check 逆向应用，保留本报告。若存在后续编辑，按差异逐段合并。禁止整体清理未跟踪目录或覆盖其他卡。
