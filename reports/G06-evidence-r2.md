# G06 供应商适配器 · 第二轮专项证据核查

2026-12-19 · M1 · **READY_FOR_REVIEW** · 仅新增本报告

| 负责人要确认的事项 | R2 结论 |
|---|---|
| 历史证据是否完整 | **G06 专项原始答复已完整取回**。全文、来源标识和校验方法见本报告附录。原文第 6 节有 3 项 P1、2 项 P2，未确认 P0、P3。编号与上轮转录逐项相符。历史运行日志与所有临时探针未完整归档。 |
| 当前代码行为 | **5/5 项专项问题在本轮覆盖的路径上验证通过**。V16、V17、V18 通过，JR-01、JR-02 在保留原流回执的组合下通过。本轮没有新确认、需要编为 R2-G06 的缺陷。 |
| 仍未覆盖 | 无真实供应商、实库结算、端到端入口、出站 H2 故障或长稳容量验证。G07 专项全文恢复和 G05 资金反例复核分别由相应负责人判断。 |
| 是否可确认新基线 | **可以提交负责人确认 G06 基线**。建议把上轮 G06 的“缺专项原文”项改为“原文已核回，待负责人确认”。当前含未跟踪文件，交接时需匹配下列摘要。未代为验收，**G08 维持 NO_GO**。 |

## 一、材料来源与可复核性

1. **第一手来源**为本机 Codex 会话“实现可复现的故障上游”中的《G06 模型供应商适配器专项 Code Review》。通过会话读取接口按 ID 两次提取同一条已完成的 `final_answer`，正文逐字相同。原答复于 2026-12-19 11:11:40 UTC+8 完成，原结论为 BLOCK。该结论对应修复前状态。
   - 会话 `01a288f6-4bf8-7433-922d-f7d35fe956e5`
   - 回合 `01a28c3a-42a4-7880-9020-15bdf293d7d1`
   - 消息 `msg_019d85e176ca2878016b25f491f39887d09a0e58c83673b636`
   - 正文 UTF-8 共 59,974 字节、1,418 行，SHA-256 为 `986a472e34ca63b97566d12e8304977fe520c01414a92e6961c24902704b1f90`。附录仅封装该公开答复，保留原有行号、原文中的历史路径及结论。
2. **关联原文**为[跨模块联合评审](/Users/Admin/.codex/visualizations/2026/12/19/01a28c53-b4da-7e80-a6ca-ed69497d9e3d/G05-G07-joint-review.md)的第 5.1 节及第 8 节，SHA-256 为 `399830ca5892a87be5b20ea2fad61b917456fe7ede713043ddbe5c9852b9e346`。联合编号保留独立来源，避免重复统计。
3. **交叉比对**使用[原始开发报告](G06.md)、[修复报告](G06-fix.md)和[上轮联合回归](G05-G07-regression.md#L47)。先提取专项原文第 6 节的标题，再核对全文编号、第 7 节待核风险、第 10 节门槛和上轮记录。G06 的五个标题直接来自原文。G06、G07 合计九个已知编号仅用作一致性检查，未据其推算分配，也未把 G07 的其余四个已知条目视为 G07 问题全集。
4. 工作树没有 `reviews/`，本地 Git 全部引用、stash、项目报告、按文件名匹配的附件和关联交付物均未找到独立的 G06 专项原文文件。联合回归第 1.2 节指向的联合原文可读。开发和修复报告只用于核对后续变化，不能替代上面第 1 项。

## 二、工作树及历史版本

- 起始分支 `main`，HEAD `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6`，本地历史共 8 个提交，最新为 G05。只有一个工作树，暂存区无差异。`git status --short` 显示 29 个修改和 18 个未跟踪条目，按文件展开为 49 个未跟踪文件，含 18 个 provider 文件和 4 个 OpenAI 向量。`git log --all -- reviews reports/G06.md reports/G06-fix.md reports/G06-review.md internal/provider testdata/openai` 无提交记录。单独检出 HEAD 无法复现受测状态。
- 开始时按上轮口径排除联合回归报告和本轮证据文件，170 个文件的清单摘要为 `078edccdfad9e519d3be2cf699b896b38dc68be23236f2a44ea86693dd94aaa8`，与[上轮基线](G05-G07-regression.md#L22)一致。执行期间观察到其他任务新增 G05 报告和账本测试，未触碰这些文件。以下局部范围在末次三轮 Race 前后均为 `91e2a26e7ce4cdf66b3684ca81932015ecdf141f8d094c02a75d77d187a29482`。

```bash
(find internal/{provider,domain,ports,testprovider,stream} testdata/{openai,stream} -type f
 printf '%s\n' go.mod go.sum) | LC_ALL=C sort | xargs shasum -a 256 | shasum -a 256
```

- 在本机临时目录 `/tmp/g06-baseline.DHmvwVJL` 找到修前 provider 源码。按相对路径排序逐文件取 SHA-256，再对清单取 SHA-256，修前 12 个文件为 `7bc5224b123466dcbedf672c1360d0397e0f5f227726287197ed85d31ac746bd`，当前 18 个文件为 `7dd59dc58147e41f4e5494fbf981ddd24fca75a6f248f92f96f52da7cec1a4a7`。原测试函数名未删除。以 `git diff --no-index --no-prefix` 取差异，仅将路径头统一为 before、after 后，与历史 G06-fix.patch 的 49,565 字节逐字节相等，涉及 12 个文件。补丁 SHA-256 为 `90a2ab5710b5bc544b0e880c12085d6a0defe609f284906050a958e3b05f63c2`。只执行反向适用性检查，未应用补丁。临时目录可能被清理。
- 修前 G02 用 HEAD 的 `internal/ports/resume.go` 核对。当前文件未提交，SHA-256 为 `7dec3ebc5b7f76b674afdffbfdcec7032b2e8b752058ab42027245fe2d160916`。旧报告所述吞掉类型化失败的分支已有后续修改。

## 三、原始问题追踪矩阵

“原文行”相对附录正文首行。旧位置采用原文并核查修前源码。下表中 O、S、H 分别为 `internal/provider/openai`、`internal/provider/sseparse`、`internal/provider/httpclient`，D 为 `internal/domain`，P 为 `internal/ports`。测试名均指现有测试。

| 原始编号、等级及原文行 | 原问题和旧位置 | 当前实现 | 关联测试与本轮结果 | 剩余风险 |
|---|---|---|---|---|
| G06-P1-001 · P1 · 697–791 | 取消清空尚未交付的已解码证据。O/adapter.go 140–163、171–183，decode.go 105–116，stream.go 43–64、83–101，P/resume.go 45–52、96–105 | [Open](../internal/provider/openai/adapter.go#L201) 完成整包校验，[acceptFrame 和 Receipt](../internal/provider/openai/receipt.go#L33) 记录事实，[fail](../internal/provider/openai/stream.go#L65) 保留执行及用量，[ReadStream](../internal/ports/resume.go#L49) 保留同次失败 | [TestCancellationKeepsDecodedEvidence、TestReceiptSurvivesReadStream、TestReceiptAtCancellationBoundary](../internal/provider/openai/receipt_test.go#L52) 均通过。完整 JSON 取消后仍为 Executed、总量 5、完成且有终值。SSE 同帧正文后取消保留 5，未见 DONE 时未完成，无终值 | 读前已取消时 ReadStream 仍可只返回取消。必须保留原始 ReceiptStream，独立记录下游交付 |
| G06-P1-002 · P1 · 792–860 | 累计快照可回退，同值尾帧确认被去重。O/decode.go 39–57、86–116，stream.go 87–101，D/event.go 23–32、86–96，types.go 100–102 | [decode](../internal/provider/openai/decode.go#L112) 保留同值输入，[acceptFrame](../internal/provider/openai/receipt.go#L69) 先标来源再去重，可信终点后才置 UsageFinal | [TestContradictoryUsage](../internal/provider/openai/receipt_test.go#L83)、[TestUsageFinality](../internal/provider/openai/receipt_test.go#L189) 通过。5→3、5→0 和改变输入量均中断，保留 5，零 End。早期量与同值尾确认各发一次，终值标志分别为假、真 | 仅适用于固定输入、累计输出。终值标志只代表协议证据，不能单独确定价格 |
| G06-P1-003 · P1 · 861–928 | 首帧 BOM 使 data 静默丢失，仍有成功 End。S/reader.go 37–49、97–119，O/stream.go 105–138 | [Reader.Next](../internal/provider/sseparse/reader.go#L50) 按完整帧在流起点仅剥离一次 BOM | [TestBOMFirstDelta](../internal/provider/openai/receipt_test.go#L110)、[TestBOMBoundaries](../internal/provider/sseparse/lifetime_test.go#L11)、TestUsageFinality/bom-error 通过。首段正文 1、End 1，逐字节输入保留内嵌字符，错误帧不成功 | LF、CRLF 在范围内，未验证仅 CR 的兼容性 |
| G06-P2-001 · P2 · 929–996 | 组帧返回即退大帧槽，底层数组仍被持有。S/reader.go 12–23、53–94、97–119，O/adapter.go 119–126 | [Event.Release](../internal/provider/sseparse/reader.go#L35) 共享幂等释放，[readEvents](../internal/provider/openai/stream.go#L142) 解码后归还，[releaseJSON](../internal/provider/openai/stream.go#L56) 关闭或取消归还 JSON 槽 | [TestExpansionLifetime](../internal/provider/sseparse/lifetime_test.go#L30)、[TestBufferedJSONSlots](../internal/provider/openai/progress_test.go#L60) 通过。预占 255 槽后第一个大帧持有最后一槽，第二个被拒。32 个 JSON 未消费时再调仍只接收 32 次，关闭后再借累计 33 | 模拟占槽验证生命周期。未实测 256 个并发解码器、全进程堆上限或长期回落 |
| G06-P2-002 · P2 · 997–1060 | 收到响应头后普通 JSON 可等到总期限。H/client.go 51–59，O/adapter.go 127–141、154–183，stream.go 65–81 | [New](../internal/provider/openai/adapter.go#L37) 默认 25 秒，[Open](../internal/provider/openai/adapter.go#L171) 独立限制普通 HTTP 交换直到正文完整 | [TestJSONFirstEventTimeout](../internal/provider/openai/progress_test.go#L18) 通过。250 ms 配置下部分 JSON 触发 DeadlineExceeded，父请求尚有效，上游退出，接收 1，费用未知 | 从请求开始计整个 JSON 期限，不逐字节续期。默认值本轮静态核实，上轮 RGDefault 的 25.003 秒未作本轮实测 |

**联合对应关系。** [联合原文第 389–401 行](/Users/Admin/.codex/visualizations/2026/12/19/01a28c53-b4da-7e80-a6ca-ed69497d9e3d/G05-G07-joint-review.md#L389)中 JR-01 和 JR-02 均为 P1，分别关联 G06-P1-002、G06-P1-001。JR-02 另涉及 G07-P1-003。联合编号不另加到五项专项发现。JR-01 的早期量、同值尾确认和倒退均复跑。JR-02 除 provider 套件外，显式运行 [testdata/stream](../testdata/stream/evidence_test.go#L54) 三种交错。每种每轮实际接收 1 次、包装流关闭 1 次、预算余占 0、下游 End 和 DONE 各 0。失败与已联合错误均可提取类型化证据，已读到 End 时原流保有完成和最终用量。

## 四、当前行为再验证

物理次数均来自回环 HTTP 服务端计数断言，按单轮列示。日志中仅 TLS 用例直接打印计数。其余依据已执行的测试源码和通过事件读取，不用客户端调用次数代替。G03 在[路径和方法匹配后、解析正文前](../internal/testprovider/server.go#L139)记录接收。没有虚构真实模型执行或账单。

| 要求 | 证据与结果 |
|---|---|
| 1 · V16 多条和重复 usage、空 choices | [TestV16SnapshotsWaitForDone](../internal/provider/openai/adapter_test.go#L63) 使用真实回环、UTF-8 跨写及合并帧，角色空帧无正文。累计 4→5→5 只交付 4、5。1 次 POST、一次 End，之后 EOF |
| 2 · Finish 后延迟 DONE | 同用例用屏障延迟 DONE。另由 [TestV16BlockedReader](../internal/provider/openai/stream_test.go#L17) 通过内存管道与虚拟时钟证明 Finish 后仍阻塞，只有 DONE 成功，取消、关闭、超时均退出。管道用例无 HTTP |
| 3 · 提前 EOF 与不完整响应 | [TestBounds](../internal/provider/sseparse/reader_test.go#L27)、[TestRejectedResponses](../internal/provider/openai/reject_test.go#L68) 覆盖未闭合 DONE、缺 Finish 和重复 Finish。TestUsageFinality 对后续 JSON 错误、供应商错误或帧过大均不返回成功。已有用量 5 但缺 DONE 时不置终值 |
| 4 · V17 跳转和复用中断 | [TestV17Redirect](../internal/provider/httpclient/client_test.go#L17) 的 307、308 各为原站 1、目标站 0。[TestV17ReusedConnectionLost](../internal/provider/openai/http_test.go#L23) 两个独立请求预热 1、故障 1，GotConn 2、复用 1，供应商共收 2，无第三次 |
| 5 · 隐式重试 | [request 和 Post](../internal/provider/httpclient/client.go#L85) 只调用一次 RoundTrip，无 Client.Do 跳转循环，POST 正长度、GetBody 为 nil、无幂等头。Go 1.27.3 的 net/http/transport.go 844–885 与 request.go 1561–1576 不支持该 H1 请求的普通重放。go list 只列 5 个非标准库包，均属本仓，无供应商 SDK。H2 能力对端实际核验证书链后协商 HTTP/1.1，ALPN 为空，接收 1 |
| 6 · 独立接收计数 | [TestLoopbackProvider](../internal/provider/openai/http_test.go#L175) 用种子 31，拆分、合并、普通响应、超大帧、SSE 和 JSON 写后断链、输出前断链共 7 例，每例实收 1。上述计数均未外推为生产计费次数 |
| 7 · V18 用量前断流 | [TestV18Interrupted](../internal/provider/openai/adapter_test.go#L119) 两例各 1 次 POST。已收到正文但缺终点，均 UpstreamInterrupted、Executed、CostUnknown，金额 nil，End 0。用量前断开为 nil，有快照断开保留 5。正文断言为非空，未断言精确分片数 |
| 8 · 执行证据 | [TestCancelTransportStages](../internal/provider/httpclient/cancel_test.go#L43) 限池时仅持有者到站，排队取消者为 NotExecuted。上传途中、等响应头时取消各到站 1，均 PossiblySent。有效正文或合法 Finish 已验证时 Receipt 为 Executed。这不证明供应商已经停止计费 |
| 9 · NoCharge 条件 | [Unsent](../internal/provider/httpclient/client.go#L158) 是该模块唯一产生 NoCharge 的入口。仅本地拒绝、出站前取消、未取得连接且失败等能证明未发送的路径与 NotExecuted 配对。TestLocalRejection、TestPolicyAndNoSend 接收 0。GotConn 后保守记可能发送。[TestStatusIsNotCostProof](../internal/provider/openai/http_test.go#L147) 的 429、503、500、401 各 1 次且均 PENDING。缺终值无确认金额，按 [ClassifyBilling](../internal/domain/decision.go#L43) 待核 |
| 10 · 凭证、幂等头、资源 | [TestWireRequest](../internal/provider/openai/http_test.go#L65) 的 JSON、SSE 各 1 次，使用配置凭证、目标、物理模型与出站白名单。两类客户端幂等头均未发送。TestCancelAndClose 覆盖父取消、Next 取消、重复关闭。[TestReleaseBodyWithoutEOF](../internal/provider/openai/progress_test.go#L110) 正常 DONE 和三种拒绝每例各 1，服务端均看到关闭。TestCancelWaitingForUsageIsolated 两路共 2 次，取消一路后另一路正常 End |

## 五、命令、环境和边界

Apple M2，darwin/arm64，Go 1.27.3，CGO_ENABLED=1。本地模块，`GOPROXY=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly`。无新测试程序。以下为本轮独立执行结果。

| 命令 | 退出码与实测 |
|---|---|
| `go test -race -count=3 ./internal/provider/...` | 0。首轮和末轮均通过。末轮 httpclient 1.402 s、openai 3.189 s、sseparse 1.367 s，每包失败 0/3 |
| `go test -json -race -count=3 ./internal/provider/...` | 0。按包名和测试名解析事件。30 个顶层用例、62 个子用例各通过 3 次，失败 0，跳过 0。父子用例不相加作独立场景数 |
| `go test -race -shuffle=1906 -count=25 -timeout=120s ./internal/provider/...` | 0。各包失败 0/25，未报告数据竞争 |
| `go test -race -count=3 -run '^TestJR02EvidenceAtCancellation$' -v ./testdata/stream` | 0。failure、joined、end 各通过 3 次 |
| `go test -race -count=3 -run '^TestReadDeadlinePreservesFailure$' -v ./internal/stream` | 0。3/3，保留 deadline 和原 Failure，关闭一次，未提交，预算余占 0 |
| `go vet ./internal/provider/...`、`go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./internal/provider/...` | 各 0。无 vet 诊断，非标准库依赖为 domain、ports 和三个 provider 包 |
| `git status --short`、`git branch --show-current`、`git rev-parse HEAD`、`git log --oneline -20`、`git diff --check` | 均 0。普通 diff 不含未跟踪文件，另核查本报告的空白、归档摘要和编号 |
| `git apply --check -R -p1 /tmp/g06-baseline.DHmvwVJL/G06-fix.patch` | 0。仅检查，无文件变更 |
| `python3 tools/plan.py check`、`python3 tools/plan.py status` | 各 0。20 卡、57 场景、2 项人工验收。G02 已验收，G08 等待 G03–G07。计划校验不计为模块测试 |

**覆盖限制。** 本轮只验证回环接收、适配器和已有端口行为。PG 持久化请求、尝试和分录均未建立，冻结及实扣不适用。未复跑真实账单、端到端 H2、H3、生产凭证、完整跨租户装配、APM 脱敏及压力测试。出站只启用 H1，未实测 GOAWAY、代理重放、TLS 失败注入。调用方重复主动 Open 仍可能重复发送。必须保留单次授权、独立终结和费用证据。未知成本不可自行释放或自动切换。

**负责人确认边界。** 原文第 7 节的 12 个待核风险保留在附录。未将第 10 节的 G02 协调及前置卡验收条件计入五个缺陷。本轮支持确认上述 G06 源码及依赖摘要，不能替代共同提交、其他卡验收或对[上轮 JR-04 / RG-01 和 RG-02](G05-G07-regression.md#L367) 的独立复验。若摘要不符，应在待确认版本重跑。未修改历史报告、业务、测试、公共契约或 progress，未执行 accept，未启动 G08。撤回本次交付仅涉及本报告。

## 附录 A · 专项原文归档

以下是修复前的历史原文。每个原文行号从围栏内第一行起算。原有链接使用当时磁盘路径。校验时取四反引号 text 围栏的内容，不包含起始围栏后的换行及结束围栏前新增的分隔换行，不做字符替换或 Unicode 规范化。

<details>
<summary>展开 G06 专项评审的原始最终答复，历史结论为 BLOCK</summary>

````text
# G06 模型供应商适配器专项 Code Review

**审查结论：BLOCK**

**G06 当前尚不满足进入 G08 集成开发的条件。**

现有实现已经具备较好的出站请求隔离、HTTP 防重放、流式解析、异常分类和资源取消机制。现有 V16、V17、V18 测试均通过，三轮 Race 测试也全部通过。

但补充受控测试确认了三个影响核心正确性的问题，涉及已完成请求的费用证据丢失、累计 Token 快照可信度，以及 SSE 正文静默丢失。

| 优先级 | 数量 | 阻塞 G08 |
|---|---:|---|
| P0 | 0 | 无已确认问题 |
| P1 | 3 | 是 |
| P2 | 2 | 否，生产放行前需要处理 |
| P3 | 0 | 否 |

本次没有发现已经发生的未经授权的重复模型调用、真实凭证泄漏、跨租户访问或实际错误扣费。G08 尚未实现，因此无法证明完整账务闭环的正确性。

---

## 审查基线

| 项目 | 实际结果 |
|---|---|
| 仓库 | `/Users/Admin/Documents/l-ai-gateway` |
| 分支 | `main` |
| HEAD | `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6` |
| 最新提交 | G05 PostgreSQL 预算账本 |
| Go | `go1.27.3 darwin/arm64` |
| 工作树 | 23 个已修改文件，5 个未跟踪条目 |
| G06 源码 | 当前位于未跟踪的 `internal/provider/` |
| G06 测试向量 | 当前位于未跟踪的 `testdata/openai/` |
| G06 开发报告 | [reports/G06.md](/Users/Admin/Documents/l-ai-gateway/reports/G06.md) |
| 审查方式 | 完整磁盘源码、直接依赖、标准库实现、现有测试及临时回环验证 |

已阅读指定的仓库约定、架构、路由、API、账务文档、OpenAPI 合同、G06/G08 任务卡、验收矩阵及开发报告。

本次覆盖了工作树中尚未提交的实现，包括 G03、G04、G05、G07 与 G06 的直接交互边界。

`python3 tools/plan.py status` 的实际结果为 G01、G02 已验收，G03 至 G07 显示可开始，G08 等待 G03 至 G07。

因此，现有开发成果与正式验收状态需要分别看待。

---

# 1. 模型供应商实际调用链

## 1.1 关键组件

| 组件 | 关键函数或结构 | 职责 |
|---|---|---|
| OpenAI Adapter | [Adapter、Config、New](​/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L19) | 绑定供应商、部署、别名、物理模型和凭证 |
| 请求编码 | [encode、Validate](​/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L64) | 文本能力校验、消息映射、输出上限、JSON 编码 |
| 请求执行 | [Open](​/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L111) | 校验 Attempt、创建 Context、发送请求、管理响应 |
| HTTP 客户端 | [New、request、Post](​/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L32) | 连接复用、凭证注入、物理发送、错误证据 |
| 普通响应 | [readJSON](​/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L171) | 限长读取、完整解码、生成领域事件 |
| SSE 分帧 | [Reader.Next、frame、parse](​/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L37) | 分帧、UTF-8 校验、多行数据合并 |
| 协议解码 | [decode、usage.snapshot](​/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L39) | Chat 响应映射和 Token 快照 |
| JSON 安全校验 | [checkWire、checkValue](​/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/wire.go#L16) | 重复字段、非法转义、嵌套深度检查 |
| 流生命周期 | [Next、Close、fail](​/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L33) | 事件交付、取消、错误证据和资源回收 |
| 事件状态机 | [Sequence.Accept](​/Users/Admin/Documents/l-ai-gateway/internal/domain/event.go#L53) | 校验事件顺序及终点 |
| 公共消费入口 | [ReadStream](​/Users/Admin/Documents/l-ai-gateway/internal/ports/resume.go#L32) | 消费、序列检查、取消和关闭 |
| 账务判定 | [ClassifyBilling、CanFallback](​/Users/Admin/Documents/l-ai-gateway/internal/domain/decision.go#L43) | 判断待核对、释放、结算和切换资格 |

## 1.2 实际调用时序

以下调用链已经能够通过现有测试和回环上游执行。G08 的 Engine、PG 预占及最终持久化尚未接入，图中明确标注了这些边界。

```mermaid
sequenceDiagram
    autonumber
    participant C as 调用方或测试程序
    participant A as OpenAI Adapter
    participant H as httpclient.Client
    participant T as http.Transport
    participant U as 模拟供应商
    participant S as EventStream
    participant P as ports.ReadStream
    participant D as domain.Sequence

    C->>A: New(Config)
    A->>H: New(endpoint, key)
    H->>T: 创建共享 HTTP/1.1 Transport

    C->>A: Validate(Intent, Candidate)
    A->>A: encode 并校验能力和长度
    A-->>C: 校验结果

    Note over C,A: G08 尚未接入 Reserve 和 BeginSend

    C->>A: Open(parent, Attempt, Intent)
    A->>A: 校验 Lease 和身份
    A->>A: 创建受总期限约束的 Context
    A->>A: encode
    A->>H: Post(ctx, body, stream)
    H->>H: 构造 POST 并注入供应商凭证
    H->>T: RoundTrip
    T->>T: 新建或复用连接
    T->>H: GotConn
    T->>U: 发送 HTTP 请求
    U-->>T: HTTP 状态和响应头
    T-->>H: Response

    alt 非 200
        H->>H: Close Body
        H-->>A: StatusError 和 Failure
        A-->>C: 类型化错误
    else 普通 JSON
        H-->>A: Response
        A->>A: 限长读取并校验完整 JSON
        A->>A: 缓存领域事件并关闭 Body
        A-->>C: Stream
    else SSE
        H-->>A: Response
        A->>S: 创建 SSE Reader 并移交 Body
        A-->>C: Stream
    end

    C->>P: ReadStream(ctx, attempt, stream, nil, consume)

    loop 消费事件
        P->>S: Next(ctx)
        opt 需要新 SSE 帧
            S->>U: 读取响应 Body
            U-->>S: SSE 字节
            S->>S: 分帧和 JSON 解码
        end
        S->>D: Accept(event)
        D-->>S: 顺序校验结果
        S-->>P: Event 或 Failure
        P->>D: 再次校验事件序列
        P->>C: consume(event)
    end

    alt 有效终点
        S->>S: Close 和 Cancel
        P-->>C: nil
    else 取消或异常
        P->>S: Close
        S->>U: 中止网络读取
        P-->>C: Context 错误或 Failure
    end

    Note over C,P: G08 尚未接入独立账务清理和最终持久化
```

## 1.3 Context 传递关系

`Adapter.Open` 在 [adapter.go 第 127–135 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L127) 创建请求级 Context。

实际期限取以下约束中的最早值。

- 父 Context 的截止时间。
- Lease 截止时间。
- Request 截止时间。
- 当前请求开始后的 120 秒。

随后传递到 `httpclient.Post`、`http.NewRequestWithContext` 和 `Transport.RoundTrip`。

SSE 的 `Next` 另外建立读操作期限，并通过 `context.AfterFunc` 调用 `Close` 中止阻塞读取。

`ports.ReadStream` 也注册了取消关闭回调。

**网络取消路径基本成立。费用证据的保存路径存在缺陷，详见 G06-P1-001。**

## 1.4 错误返回路径

| 发生阶段 | 返回方式 | 执行和费用证据 |
|---|---|---|
| 初始化配置错误 | `domain.InvalidRequest` | 尚未出站 |
| 本地编码或能力校验失败 | `Unsent` | `NotExecuted + NoCharge` |
| JSON 并发槽不足 | `Unsent(Unavailable)` | `NotExecuted + NoCharge` |
| 建连前失败 | `Unsent` | `NotExecuted + NoCharge` |
| 获取连接后异常 | `domain.Failure` | `PossiblySent + CostUnknown` |
| 非 200 | `StatusError` | `PossiblySent + CostUnknown` |
| JSON/SSE 协议异常 | `stream.fail` | 保留已经记录的执行及用量证据 |
| 已交付有效正文后断流 | `domain.Failure` | `Executed + CostUnknown` |
| 用户主动取消 | Context 错误或联合错误 | 公共消费路径可能丢失证据 |
| 正常结束 | `End` | 完整性成立，费用可信度另行判断 |

---

# 2. HTTP Client 与连接池审查结果

## 2.1 Transport 配置

核心代码位于 [httpclient/client.go 第 32–63 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L32)。

| 检查项 | 当前实现 | 审查结果 |
|---|---|---|
| 每请求创建 Client | 否 | 合理 |
| 每请求创建 Transport | 否 | 合理 |
| 连接复用 | 支持 HTTP/1.1 Keep-Alive | 已实测 |
| `MaxIdleConns` | 0 | 全局空闲连接不额外限制 |
| `MaxIdleConnsPerHost` | 16 | 单端点场景可作为起始值 |
| `MaxConnsPerHost` | 0 | 活跃连接无限制，需要上层准入 |
| `IdleConnTimeout` | 30 秒 | 合理，待负载验证 |
| TCP Dial Timeout | 3 秒 | 符合当前联调参数 |
| `TLSHandshakeTimeout` | 3 秒 | 合理 |
| `ResponseHeaderTimeout` | 25 秒 | 仅覆盖响应头等待 |
| 响应头上限 | 32 KiB | 有明确限制 |
| HTTP/2 | 显式禁用 | 当前防重放策略的一部分 |
| TLS 证书验证 | 标准库正常校验 | 通过受控 TLS 验证 |
| 自动解压 | 禁用 | 有效 |
| 环境代理 | 未启用 | 有效 |
| 空闲连接关闭 | 提供 `CloseIdleConnections` | 应用关闭接线待验证 |

当前每个 Adapter 持有自己的 Transport。

只要后续应用按照部署维度复用 Adapter，便不会为每次模型请求重复建立连接池。G08 需要保证 Adapter 的生命周期覆盖多个请求，并在配置淘汰或进程退出时关闭空闲连接。

### 活跃连接容量

`MaxConnsPerHost=0` 使 Transport 自身没有活跃连接上限。

普通 JSON 请求另有 32 个并发读取槽。SSE 没有对应的活跃流数量限制。

当前没有发现连接池满后永久等待的问题，但高并发 SSE 存在文件描述符、连接数和内存持续增长的风险，必须结合上层准入验证。

## 2.2 重定向与隐式重试

这是本次审查中实现比较可靠的部分。

[client.go 第 85–122 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L85) 使用以下组合。

- 直接调用 `Transport.RoundTrip`。
- 请求方法固定为 POST。
- 请求正文长度明确且大于零。
- `io.NopCloser` 包装正文 Reader。
- `Request.GetBody == nil`。
- 不传递客户端 `Idempotency-Key`。
- 不传递 `X-Idempotency-Key`。
- 未引入模型供应商 SDK。
- 显式限定 HTTP/1.1。

### 专项核查

| 项目 | 实际结果 |
|---|---|
| `http.Client.CheckRedirect` | 未走 `http.Client.Do`，不存在自动跳转流程 |
| HTTP 307 | 原地址接收 1 次，目标地址接收 0 次 |
| HTTP 308 | 原地址接收 1 次，目标地址接收 0 次 |
| `Request.GetBody` | 实测为 `nil` |
| 入站幂等头 | 未进入出站请求 |
| SDK 重试 | 无 SDK 调用路径 |
| 连接复用失败 | 实测未产生额外物理请求 |
| HTTP/2 GOAWAY | 当前出站路径禁用 H2，未进入该机制 |

结合本机 Go 1.27.3 标准库 `net/http/transport.go` 的重试判断，当前非空、不可重新构造正文的 POST 不满足普通 HTTP/1.1 自动重放条件。

相关测试位于：

- [client_test.go 第 17–69 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client_test.go#L17)
- [http_test.go 第 23–63 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/http_test.go#L23)

### 实际物理请求次数

| 受控场景 | 主站收到请求 | 重定向站收到请求 | 额外调用 |
|---|---:|---:|---:|
| 307 | 1 | 0 | 0 |
| 308 | 1 | 0 | 0 |
| 首次正常请求 | 1 | — | 0 |
| 后续复用连接中断 | 1 | — | 0 |
| 请求体读取 1 字节后断开 | 1 | — | 0 |
| 请求体读取完成后断开 | 1 | — | 0 |
| 返回 429 | 1 | — | 0 |

复用连接测试还确认了 `GotConn=2`、`Reused=1`，供应商共收到两个不同逻辑请求对应的两次 POST。

**在已执行的受控场景中，没有发现单次 `Open` 被 Transport 隐式重放。**

## 2.3 同一 Attempt 重复调用边界

额外受控测试使用相同的 `Attempt`、`Lease` 和 Request ID，主动连续调用两次 `Open`。

实际结果如下。

| 指标 | 结果 |
|---|---:|
| 主动调用 `Open` | 2 |
| 模拟供应商物理接收 | 2 |
| 成功终点 | 2 |

这是明确的调用方边界。

[adapter.go 第 109–115 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L109) 明确说明 Lease 校验用于防止混用，无法防止多个发送者。

[ports.go 第 17–31 行](/Users/Admin/Documents/l-ai-gateway/internal/ports/ports.go#L17) 要求只有确认成功的 `BeginSend` 才能授权一次发送。

该测试没有证明 G06 存在自动重试缺陷。它证明了 G08 必须严格保证同一 Attempt 只有唯一发送者。

## 2.4 不同网络阶段的执行证据

[client.go 第 110–176 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L110) 使用 `httptrace.GotConn` 作为保守分界。

| 失败阶段 | 当前分类 | 实测或源码依据 |
|---|---|---|
| 本地校验失败 | `NotExecuted / NoCharge` | 实测物理接收 0 |
| TCP 连接失败 | `NotExecuted / NoCharge` | 关闭回环服务后实测 |
| TLS 握手失败 | `NotExecuted / NoCharge` | 补充测试 HTTP Handler 接收 0 |
| 已获取连接，尚无正文发送证明 | `PossiblySent / CostUnknown` | 源码保守分类 |
| 供应商 Handler 未读取正文即断开 | `PossiblySent / CostUnknown` | 实测接收 1 次 |
| 供应商读取 1 字节后断开 | `PossiblySent / CostUnknown` | 实测接收 1 次 |
| 供应商读取完整正文后断开 | `PossiblySent / CostUnknown` | 实测接收 1 次 |
| 供应商返回 HTTP 429 | `PossiblySent / CostUnknown` | 实测接收 1 次 |
| 已交付正文或合法 Finish | `Executed / CostUnknown` | V18 实测 |

这里有一个重要区别。

供应商 Handler 读取了零字节，只能证明应用层没有消费正文，无法证明客户端没有发送正文，也无法证明供应商没有执行。

当前对这一情况保留未知费用，符合仓库的保守账务原则。

## 2.5 HTTP 状态处理

[client.go 第 137–155 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L137)

| HTTP 状态 | 领域错误 | 自动重试 |
|---|---|---|
| 200 | 继续解析 | 否 |
| 307 / 308 | `UpstreamFailure` | 否 |
| 401 / 403 | `UpstreamFailure` | 否 |
| 429 | `RateLimited` | 否 |
| 500 | `UpstreamFailure` | 否 |
| 503 | `Unavailable` | 否 |
| 504 | `DeadlineExceeded` | 否 |

非成功响应关闭 Body，只保留状态码、经过过滤的供应商请求 ID、数值型 `Retry-After` 等元数据。

未发现仅凭 429 或 5xx 就默认零费用的路径。

---

# 3. SSE 协议解析审查结果

核心实现位于：

- [sseparse/reader.go 第 12–119 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L12)
- [openai/stream.go 第 105–138 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L105)
- [openai/decode.go 第 59–118 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L59)
- [domain/event.go 第 53–110 行](/Users/Admin/Documents/l-ai-gateway/internal/domain/event.go#L53)

## 3.1 协议场景检查

| 场景 | 当前行为 | 结果 |
|---|---|---|
| 单事件跨多个 Read | 累积至完整空行边界 | 通过 |
| 多事件合并读取 | 按边界逐事件返回 | 通过 |
| UTF-8 中文字符跨 Read | 完整帧组装后校验 | 通过 |
| LF | 支持 | 通过 |
| CRLF | 支持 | 通过 |
| 连续空行 | 跳过 | 通过 |
| 注释及 ping | 跳过，不延长有效进展期限 | 通过 |
| 多行 `data` | 以换行合并 | 通过 |
| 空 `data` | 适配器忽略 | 通过 |
| 只有 role | 不生成正文事件 | 通过 |
| 只有 usage | 允许有效快照 | 通过 |
| 空 choices | 允许携带有效 usage 的流式块 | 通过 |
| 重复 finish | 拒绝 | 通过 |
| finish 后延迟 DONE | 继续等待 | 通过 |
| JSON 格式错误 | 返回协议中断 | 通过 |
| 未知事件名称 | `UnsupportedCapability` | 通过 |
| 单行超长 | 返回 `ErrTooLarge` | 通过 |
| 单事件超长 | 返回 `ErrTooLarge` | 通过 |
| 缺失 DONE | 返回 `UpstreamInterrupted` | 通过 |
| 中途 EOF | 不补成功终点 | 通过 |
| 上游 `event: error` | `UpstreamFailure` | 通过 |
| 首帧带 UTF-8 BOM | 首个正文可能被静默忽略 | **失败** |
| 仅 CR 分隔 | 中断 | 当前兼容性限制 |

仅 CR 分隔没有列入当前仓库规定的 LF、CRLF 支持范围，本次未单独认定为阻塞缺陷。

## 3.2 内存上限与退出行为

| 项目 | 实际限制 |
|---|---|
| 默认底层 `bufio.Reader` | 约 4 KiB |
| 常规事件工作水位 | 64 KiB |
| 单事件硬上限 | 256 KiB |
| 单行上限 | 受整帧 256 KiB 上限约束 |
| 大帧扩容槽 | 256 个 |
| 并发大帧组装预算 | 64 MiB |
| 普通 JSON 上限 | 1 MiB |
| JSON 并发读取槽 | 32 个 |
| SSE 整条流累计字节上限 | 未单独设置 |
| SSE 生命周期总期限 | 最长 120 秒，受更短期限约束 |

事件限制计算包含字段名、注释、换行和分隔空行。

实现采用 `bufio.Reader.ReadSlice`，能够处理 `bufio.ErrBufferFull`，不存在 `bufio.Scanner` 默认 64 KiB 长度导致正常大事件被误拒的问题。

多行 `data` 使用原始缓冲区原地压缩，避免了反复字符串拼接。

### 异常退出

| 错误 | 上层结果 |
|---|---|
| `ErrTooLarge` | `PayloadTooLarge` |
| `ErrCapacity` | `Unavailable` |
| `ErrInvalid` | `UpstreamInterrupted` |
| `io.ErrUnexpectedEOF` | `UpstreamInterrupted` |
| 缺少有效 Finish | `UpstreamInterrupted` |
| 上游错误事件 | `UpstreamFailure` |

需要特别注意，64 MiB 配额只覆盖大帧的组装过程。返回事件所持有的底层数组、后续 JSON 解码以及其他缓冲区不在该配额的完整生命周期内。

详见 G06-P2-001。

## 3.3 Finish 与 End

[domain/event.go 第 77–104 行](/Users/Admin/Documents/l-ai-gateway/internal/domain/event.go#L77) 已明确区分两个事件。

- `Finish` 表示模型返回了可接受的结束原因。
- `End` 表示协议成功终止。
- Finish 后允许继续接收 usage。
- 没有 Finish 的 `[DONE]` 会被拒绝。
- 普通 EOF 无法替代 `[DONE]`。
- 重复 Finish 会被拒绝。
- Finish 后再出现正文会被拒绝。

这一设计符合当前网关的流式提交约定。

### 补充验证发现的例外

首个正文事件带有 UTF-8 BOM 时，当前分帧器会忽略首个 `data` 字段。

之后的 Finish、Usage 和 DONE 仍然能够正常到达，最终错误地返回成功。

这是已复现的数据完整性缺陷。

---

# 4. Token 统计与资金语义审查结果

## 4.1 请求参数与模型映射

[adapter.go 第 47–107 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L47)

| 参数 | 当前行为 | 评价 |
|---|---|---|
| `model` | 校验逻辑别名，出站使用服务端物理模型 | 正确 |
| `messages` | 按原始顺序编码 | 正确 |
| `role` | 仅允许 system、user、assistant | 符合范围 |
| `content` | 非空及 UTF-8 校验 | 正确 |
| `stream` | 使用领域能力要求 | 正确 |
| `max_completion_tokens` | 必须为正且不超过候选上限 | 正确 |
| `stream_options` | 仅流式请求注入 | 正确 |
| `include_usage` | 流式固定开启 | 正确 |
| `finish_reason` | 接受 stop、length、content_filter | 符合当前领域枚举 |
| `usage` | 映射为三个 int64 | 需要完善可信度判断 |

系统消息保持原来角色和顺序，没有发现将 system 消息拼接到 user 正文的行为。

入口层的未知请求字段由 [access/common/parse.go 第 58–113 行](/Users/Admin/Documents/l-ai-gateway/internal/access/common/parse.go#L58) 负责拒绝。

G06 接收已经规范化的 `domain.Intent`，无法自行恢复入口未保留的原始字段。因此 G08 必须继续经过现有严格解析和能力校验路径。

当前文本 Chat 子集范围内，没有发现已支持参数被静默删除的问题。

## 4.2 Token 数值校验

[decode.go 第 39–57 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L39) 使用指针区分字段缺失和显式零值。

当前验证条件包括：

- 三个 Token 字段必须同时存在。
- 输入、输出 Token 不得为负。
- 总 Token 不得小于输入 Token。
- `total_tokens - prompt_tokens` 必须等于 `completion_tokens`。

使用减法检查避免了直接相加产生整数溢出。

补充测试得到以下结果。

| 样本 | 实际行为 |
|---|---|
| 合法合计 5 | 正常接收 |
| 缺少单项 Token | 拒绝 |
| 输入输出与总量不一致 | 拒绝 |
| `int64` 最大值合法组合 | 正常接收 |
| 超过 `int64` 最大值 | 拒绝，无成功终点 |
| 重复 JSON 字段 | 拒绝 |
| 相同 usage 重复出现 | 不重复累计 |
| 累计用量从 5 回退到 3 | **接受并成功结束** |
| 累计用量从 5 回退到 0 | **接受并成功结束** |

没有发现 Token 求和环节的整数溢出缺陷。

## 4.3 快照与最终用量

当前去重逻辑位于 [decode.go 第 112–116 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L112)。

逻辑等价于：

```go
if u != nil && (s.usage == nil || *u != *s.usage) {
    // 产生新的 UsageEvent
}
```

该实现解决了重复快照累计问题。

它仍然缺少跨快照一致性校验，以及最终用量可信度的表达。

补充受控测试记录如下。

| 上游事件顺序 | Adapter 输出快照 | End | 返回结果 |
|---|---|---:|---|
| 正文 → Finish → 5 → DONE | `[5]` | 1 | 成功 |
| 正文 → Finish → 5 → 3 → DONE | `[5,3]` | 1 | 成功 |
| 正文 → Finish → 5 → 0 → DONE | `[5,0]` | 1 | 成功 |
| 早期用量 3 → 正文 → Finish → DONE | `[3]` | 1 | 成功 |
| 早期用量 5 → 正文 → Finish → DONE | `[5]` | 1 | 成功 |
| 早期用量 5 → 正文 → Finish → 最终用量 5 → DONE | `[5]` | 1 | 成功 |

最后两种场景对上层呈现相同的事件序列。

G08 无法仅凭现有事件流区分供应商是否在结束阶段再次确认了相同的用量。

## 4.4 缓存 Token 和计费维度

[decode.go 第 39–46 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L39) 接收：

- `prompt_tokens_details`
- `completion_tokens_details`

随后没有将其映射到领域用量中。

补充测试在 usage 中加入缓存 Token 子项，最终仍然只得到相同的输入、输出和总 Token。

[domain/types.go 第 91–102 行](/Users/Admin/Documents/l-ai-gateway/internal/domain/types.go#L91) 的 PriceBook 确实只支持普通输入和输出两种互斥价格维度。

对于经过确认、所有输入统一定价的文本模型，这一处理可以成立。已经包含在总输出中的推理 Token 也不应重复累计。

对于缓存命中具有独立折扣、服务层级改变价格或存在额外计费项的模型，当前结构无法完整表达真实费用。

[docs/ledger.md 第 7 行](/Users/Admin/Documents/l-ai-gateway/docs/ledger.md#L7) 已经要求未知费用维度不得进入硬预算池。

因此 G08 初始部署必须限制在现有 PriceBook 可以准确表达的模型和账户配置内。

## 4.5 供应商请求标识

[client.go 第 65–73 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L65) 只保留单一、符合安全字符范围、长度不超过 256 的 `X-Request-Id`。

正文中的生成 ID 用于检测流中 ID 变化。

实际行为为：

- 合法响应头 ID 能进入事件和部分失败证据。
- 多个同名 ID 或格式异常时返回空值。
- 没有响应头 ID 时不会自动使用正文生成 ID 补位。
- 正文生成 ID 不会直接进入普通日志。

该策略降低了不可信 ID 带来的日志风险，但缺少请求标识时的对账策略仍需要后续确认。

## 4.6 G08 能否获得必要的资金语义

| G08 需要判断的事实 | 当前能力 | 结论 |
|---|---|---|
| 请求确定没有发送 | `NotExecuted` | 可以 |
| 请求可能已经发送 | `PossiblySent` | 可以 |
| 请求已经执行 | 有效正文或 Finish 后标识 | 部分可以 |
| 响应是否完整 | `End` | 可以，存在晚取消例外 |
| 最终用量是否可信 | 无最终性及异常快照标识 | **不足** |
| 是否有明确零费用证据 | `NoCharge` | 可以 |
| 是否需要 PENDING | 领域层可判定 | 可以，但依赖证据完整性 |
| 是否允许后续切换 | `CanFallback` | 领域层已提供保守判断 |
| 取消后保留已获得证据 | 可能丢失 | **不足** |

[decision.go 第 43–65 行](/Users/Admin/Documents/l-ai-gateway/internal/domain/decision.go#L43) 的账务分类本身比较稳健。

只有满足明确的未执行及零费用证据，才允许释放预占。缺少可信费用证据时默认保留 `PENDING`。

当前未发现 G06 将缺失 usage 自动转换为零费用的代码。

---

# 5. 全部资源生命周期审查结果

## 5.1 资源所有权

| 资源 | 创建位置 | 释放方式 | 审查结果 |
|---|---|---|---|
| HTTP Request | `Client.request` | Transport 管理请求正文 | 正常 |
| HTTP Transport | `httpclient.New` | `CloseIdleConnections` | 应用接线待验证 |
| 非 200 响应 Body | `Post` | 当场关闭 | 正常 |
| 非法响应类型 Body | `Open` | `s.fail → Close` | 正常 |
| 普通 JSON Body | `Open/readJSON` | 成功读取后关闭 | 正常 |
| 普通 JSON 解析失败 | `readJSON` | `s.fail → Close` | 正常 |
| SSE Body | `Open` | 移交 Stream，终点或异常关闭 | 正常 |
| 请求 Context | `Open` | 失败或 `Close` 时取消 | 正常 |
| 单次读取 Context | `Next` | `defer stop()` | 正常 |
| 取消回调 | `Next`、`ReadStream` | 停止回调或执行关闭 | 正常 |
| SSE Buffer | `Reader.frame` | 返回后由 GC 回收 | 配额生命周期不足 |
| JSON 读取槽 | `Open` | `defer` 释放 | 并发限制有效 |
| 大帧扩容槽 | `Reader.frame` | `defer` 释放 | 释放过早 |
| 事件队列 | `stream.pending` | 消费时清空元素，失败时丢弃 | 有证据丢失问题 |
| EventStream | `Open` | `ReadStream` 或调用者关闭 | 所有权明确 |

## 5.2 取消与阻塞 Read

[stream.go 第 33–81 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L33) 使用 `sync.Once` 实现幂等关闭。

现有测试 [http_test.go 第 217–267 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/http_test.go#L217) 实际覆盖：

- 取消父 Context。
- 取消单次 Next 的 Context。
- 主动关闭 Stream。
- 重复关闭 Stream。
- 阻塞读取退出。
- 上游 Handler 感知取消并退出。

全部通过。

额外并发回环测试使用同一个 Adapter 同时处理两个请求。

| 指标 | 实际结果 |
|---|---|
| 模拟上游接收 | 2 |
| 第一条流 | 主动取消 |
| 上游观察到第一条流停止 | 1 |
| 第二条流正常 End | 1 |
| 第二条流错误 | 无 |

没有发现单个请求取消导致共享 Transport 的其他请求被关闭。

由于当前出站采用 HTTP/1.1，本次验证的是同一 Client 下不同活跃连接的隔离性。HTTP/2 同连接多流隔离不在该测试覆盖范围内。

## 5.3 Goroutine、Timer 与 Channel

当前 SSE 采用由消费方驱动的同步读取。

没有为每个流额外建立独立的持续生产 Goroutine，也没有无上限的事件 Channel。

这一方式有利于：

- 避免消费者退出后生产者继续无限发送。
- 通过同步消费形成背压。
- 通过关闭 Body 打断阻塞读取。
- 限制每条流的待交付事件数量。

`context.AfterFunc` 仍可能在取消时创建短生命周期回调，现有关闭逻辑使用 `sync.Once` 和 `sync.OnceValue` 控制重复执行。

三轮 Race 和现有取消测试未发现数据竞争或阻塞泄漏。

尚未进行长时间并发压测及 Goroutine 基线回落测试，因此不能据此断言生产负载下完全不存在泄漏。

## 5.4 慢响应与超时

补充回环测试让模拟供应商立即返回成功响应头，随后停止发送正文。

测试分别使用普通 JSON 和 SSE，父 Context 为 27 秒，请求及 Lease 期限为 28 秒。

| 类型 | 实际行为 |
|---|---|
| SSE | `Open` 约 3 ms 返回，约 25 秒后读取超时 |
| 普通 JSON | `Open` 一直阻塞，约 27 秒后随父 Context 超时 |
| 上游物理接收 | 共 2 次 |

普通 JSON 没有独立的首正文或读取进展保护。

所有路径仍受总期限约束，没有复现永久阻塞。该问题会影响慢供应商条件下的并发容量，详见 G06-P2-002。

## 5.5 安全边界

| 安全检查 | 实际结果 |
|---|---|
| 供应商地址来自服务端配置 | 是 |
| 请求参数覆盖出站地址 | 未发现路径 |
| 明文 HTTP | 只允许字面量回环地址 |
| URL 内嵌凭证 | 拒绝 |
| 查询参数及 Fragment | 拒绝可识别的非空配置 |
| TLS 证书及主机名校验 | 标准库默认验证 |
| 用户 Authorization 透传 | 未发现 |
| 供应商 API Key 替换 | 正确 |
| 任意请求头透传 | 未发现 |
| 入站幂等键外泄 | 测试通过 |
| 上游完整错误正文外泄 | 未发现 |
| 普通日志记录正文或密钥 | G06 中未发现 |
| 压缩炸弹 | 禁用自动解压并拒绝非 identity 编码 |
| 请求大小 | 1 MiB |
| 普通响应大小 | 1 MiB |
| 流式事件大小 | 256 KiB |
| 跨租户凭证隔离 | 需要 G08 授权和装配验证 |

额外测试确认，调用者通过父 Context 安装的 `httptrace.WroteHeaderField` 回调能够观察到供应商 Authorization 请求头。

这是进程内部追踪能力。当前没有发现调用链将其写入普通日志，也没有证明发生凭证泄漏。

后续接入 HTTP Trace、APM 或调试中间件时必须禁止记录完整敏感请求头。

---

# 6. 已确认问题清单

## G06-P1-001　上游已完成后取消，已获得的执行及费用证据可能丢失

**优先级：P1**

**是否阻塞 G08：是**

### 代码位置

| 文件 | 行号 | 函数 |
|---|---:|---|
| [adapter.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L140) | 140–163 | `Adapter.Open` |
| [adapter.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L171) | 171–183 | `stream.readJSON` |
| [decode.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L105) | 105–116 | `stream.decode` |
| [stream.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L43) | 43–64 | `stream.fail`、`Next` |
| [stream.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L83) | 83–101 | `stream.Next` |
| [resume.go](/Users/Admin/Documents/l-ai-gateway/internal/ports/resume.go#L45) | 45–52、96–105 | `ports.ReadStream` |

### 触发条件

供应商已经完整返回普通 JSON，包括合法正文、结束原因和 usage。Adapter 已经读取并关闭响应 Body。

客户端在 `Open` 返回之后、领域事件全部交付之前断开。

SSE 在一个帧中同时包含正文、Finish 和 Usage 时也存在相似问题。

### 源码证据与根因

普通 JSON 的全部内容已经在 `Open` 中读取并完成协议解码。

此时解析出的事件只进入 `s.pending`。

真正更新 `s.usage`、`s.executed` 的操作发生在事件逐个从 `Next` 返回时。

一旦 Context 先进入取消状态，`Next` 会调用 `fail`，随后执行：

```go
s.pending = nil
```

尚未交付的用量及终点信息由此被丢弃。

公共 `ports.ReadStream` 在调用 `Next` 前后还会直接返回 `ctx.Err()`，进一步导致已经产生的类型化错误证据无法返回给调用者。

### 最小复现及实际证据

使用回环 HTTP 上游返回合法普通 JSON，输入 3 Token、输出 2 Token、合计 5 Token，并带合法供应商请求 ID。

| 场景 | 物理接收 | 返回用量 | End | 错误证据 |
|---|---:|---|---:|---|
| 正常完整消费 | 1 | `[5]` | 1 | 无错误 |
| `Open` 成功后立即取消，再调用 `ReadStream` | 1 | 空 | 0 | 仅 `context canceled` |
| `Open` 成功后取消，直接调用 `Next` | 1 | 空 | 0 | `PossiblySent`，Usage 为空 |
| 收到正文事件后取消 | 1 | 空 | 0 | 仅 `context canceled` |
| SSE 同帧正文及用量，正文后取消 | 1 | 空 | 0 | `Executed`，Usage 为空 |

普通 JSON 场景中，上游响应早已完整读取。

该行为与 [architecture.md 第 112–114 行](/Users/Admin/Documents/l-ai-gateway/docs/architecture.md#L112) 关于完整执行与晚到取消分开处理的约定冲突。

### 影响范围

- 已经完成的请求可能被错误识别为执行情况未知。
- 已获得的供应商实际用量可能无法用于结算。
- 对账系统可能产生额外的 PENDING。
- 部分取消路径可能丢失供应商请求 ID。
- 无法可靠区分模型执行成功与下游投递失败。

当前尚未执行真实 PG 结算，未确认发生实际错扣或漏扣。

### 建议修复

将以下事实独立保存。

1. 已经从上游读取并验证的执行证据。
2. 已观察到的最新有效 usage。
3. 可信的上游完整终点。
4. 已经向下游交付的事件及提交状态。

为 Stream 提供无正文的执行结果快照，或者通过扩展终结结果接口，使调用者在关闭后仍能获得已确认的证据。

需要协调 G02 公共端口和 G08 Engine 的终结契约。

取消时仍应立即停止网络读取。尚未收到可信终点的 SSE 只能保留已观察到的快照，不能补造成功。

### 建议回归测试

- JSON 完整读取后、第一次 `Next` 前取消。
- JSON 正文交付后、Usage 交付前取消。
- SSE 同帧包含正文、Finish 和 Usage，在事件之间取消。
- 下游 `consume` 返回写入错误。
- 已确认完整终点与取消同时发生。
- 验证供应商请求 ID、执行证据、Usage 和下游交付状态分别正确。

---

## G06-P1-002　累计 Token 快照允许异常回退，最终费用可信度无法表达

**优先级：P1**

**是否阻塞 G08：是**

### 代码位置

| 文件 | 行号 | 函数或结构 |
|---|---:|---|
| [decode.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L39) | 39–57 | `usage.snapshot` |
| [decode.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L86) | 86–116 | `stream.decode` |
| [stream.go](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L87) | 87–101 | `stream.Next` |
| [event.go](/Users/Admin/Documents/l-ai-gateway/internal/domain/event.go#L23) | 23–32、86–96 | `Event`、`Sequence.accept` |
| [types.go](/Users/Admin/Documents/l-ai-gateway/internal/domain/types.go#L100) | 100–102 | `Usage` |

### 触发条件

供应商依次发送多条结构合法但相互矛盾的累计快照，或者只发送早期快照后正常结束。

### 源码证据与根因

当前检查单个快照的数字合法性，并使用整体相等判断进行去重。

没有校验累计快照之间的关系，也没有表达快照是中间观测、最终用量还是存在矛盾的异常证据。

### 最小复现及实际证据

构造同一次生成的 SSE。

| 快照顺序 | 实际输出 | 最终状态 |
|---|---|---|
| `(3,2,5)` → `(3,0,3)` | `[5,3]` | End 成功 |
| `(3,2,5)` → `(0,0,0)` | `[5,0]` | End 成功 |
| 仅早期 `(3,0,3)`，其后继续生成正文 | `[3]` | End 成功 |
| 早期和最终相同的 `(3,2,5)` | `[5]` | End 成功 |

每个样本的物理接收次数均为 1。

最后相同的快照被正确去重，但其最终确认语义也被一并消除。

### 影响范围

若 G08 将最后一次 `UsageEvent` 直接视为 `VerifiedUsage`，异常回退可能导致低估成本，早期快照也可能被误用作最终结算依据。

当前 Adapter 尚未自行生成 `VerifiedUsage` 或 `NoCharge`，因此这是已确认的证据表达缺陷，实际错误扣费尚未发生验证。

### 建议修复

- 按当前供应商的累计用量契约校验跨快照一致性。
- 对输入数量变化、输出数量回退、已生成正文后异常清零等情况建立明确处理规则。
- 对存在矛盾的快照保留异常证据，费用进入待核对。
- 区分中间快照与可用于结算的最终快照。
- 相同数值的最终快照允许更新可信度，不重复累计 Token。

不得简单通过求和或无条件取最大值掩盖供应商异常。

### 建议回归测试

- `5 → 5`，不重复累计。
- `4 → 5 → 5`，最终值为 5。
- `5 → 3`，不可直接确认费用。
- `5 → 0`，不得释放预占。
- 中间快照后继续产生正文，随后缺失最终 usage。
- 中间快照与最终快照相同，保留最终确认事实。
- 正常 End 且完全没有 usage，内容成功、费用待核。

---

## G06-P1-003　SSE 首帧带 UTF-8 BOM 时正文静默丢失

**优先级：P1**

**是否阻塞 G08：是**

### 代码位置

- [sseparse/reader.go 第 37–49 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L37)，`Reader.Next`
- [sseparse/reader.go 第 97–119 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L97)，`parse`
- [openai/stream.go 第 105–138 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L105)，`stream.readEvents`

### 触发条件

供应商返回的 SSE 字节流以 UTF-8 BOM `EF BB BF` 开头，首个字段恰好是包含有效模型正文的 `data`。

### 源码证据与根因

当前实现先校验 UTF-8，然后直接按字段名称匹配：

```go
switch string(field) {
case "event":
case "data":
}
```

BOM 本身是合法 UTF-8。

首个字段实际被解析为 `\uFEFFdata`，无法匹配 `data`，从而被作为未知字段忽略。

由于后续 Finish 和 DONE 合法，整个响应最终仍然成功。

### 最小复现及实际证据

使用相同回环上游响应，在第二次测试中仅增加流起始 BOM。

| 场景 | 物理接收 | 正文事件数 | 用量 | End | 错误 |
|---|---:|---:|---|---:|---|
| 无 BOM | 1 | 1 | `[5]` | 1 | 无 |
| 有 BOM | 1 | **0** | `[5]` | 1 | 无 |

该问题能够稳定复现。

### 影响范围

- 客户端收到不完整的模型输出。
- 如果第一帧包含全部正文，最终会得到空内容。
- 供应商返回正常费用，网关却交付缺失内容。
- 监控仍可能记录为成功请求。

### 建议修复

在 SSE 字节流绝对起始位置识别并移除一次可选 UTF-8 BOM。

确保 BOM 自身跨多个 Read 时可以正确处理，正文内部的 U+FEFF 必须正常保留。

### 建议回归测试

- BOM 后首个字段为正文 `data`。
- BOM 分别拆成三个单字节 Read。
- BOM 后首个字段为 `event: error`。
- 首帧仅 role，第二帧正文。
- 正文内部包含 U+FEFF。
- 无 BOM 的现有测试全部继续通过。

---

## G06-P2-001　SSE 大帧配额在缓冲区实际使用结束前释放

**优先级：P2**

**是否阻塞 G08：否，生产容量放行前需要处理**

### 代码位置

- [reader.go 第 12–23 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L12)，`expansions`
- [reader.go 第 53–94 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L53)，`Reader.frame`
- [reader.go 第 97–119 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/sseparse/reader.go#L97)，`parse`
- [adapter.go 第 119–126 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L119)，`Adapter.Open`

### 触发条件

多个大帧完成组装后，返回的事件缓冲区仍被解析器调用者持有，或者大量并发流同时进行大帧 JSON 解码。

### 源码证据与根因

扩容槽在 `Reader.frame` 内申请：

```go
case expansions <- struct{}{}:
    defer func() { <-expansions }()
```

函数返回时立即归还槽。

然而 `Event.Data` 仍然引用刚申请的底层字节数组。后续 UTF-8 校验、字段解析和 JSON 解码均发生在该配额归还之后。

### 最小复现及实际证据

在独立受控程序中连续读取 257 个略超过 64 KiB 工作水位的 SSE 事件，并保留返回的数据切片。

| 指标 | 实测 |
|---|---:|
| 返回事件数 | 257 |
| 单事件数据长度 | 65,536 B |
| 单事件切片容量 | 262,144 B |
| 底层数组容量合计 | 67,371,008 B |
| 名义扩容预算 | 67,108,864 B |
| 是否触发容量错误 | 否 |

该实验刻意保留了全部返回切片，证明配额无法约束已经返回的活跃缓冲区。

正常 Adapter 使用同步消费，尚未证明生产环境会同时保留同等数量的大帧，也没有证据表明存在永久内存泄漏。

### 影响范围

- 高并发大事件条件下，全局实际活跃内存可能超过扩容预算。
- 内存规划可能低估 JSON 解码及大帧存活期间的峰值。
- 普通 JSON 的 32 个读取槽也无法限制 `Open` 返回后仍被持有的完整结果。

### 建议修复

将大帧配额生命周期延长至解码或消费结束，可考虑带释放语义的事件缓冲区，或者在受控回调内完成解析。

同时为入口、普通结果缓存及事件解码建立一致的字节预算。

### 建议回归测试

- 256 个并发大帧在解码阶段阻塞。
- 第 257 个大帧受到明确限制。
- 解码失败、主动取消、正常完成均释放配额。
- 检查常规小帧不被大帧长期占用阻塞。

---

## G06-P2-002　普通 JSON 响应缺少独立正文进展超时

**优先级：P2**

**是否阻塞 G08：否，联调前应明确超时策略**

### 代码位置

- [client.go 第 51–59 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L51)，`httpclient.New`
- [adapter.go 第 127–141 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L127)，`Adapter.Open`
- [adapter.go 第 154–183 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L154)，`readJSON`
- [stream.go 第 65–81 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L65)，`Next`

### 触发条件

供应商及时返回 HTTP 成功响应头，但迟迟不发送 JSON 正文。

### 源码证据与根因

`ResponseHeaderTimeout` 只覆盖等待响应头阶段。

普通响应使用：

```go
io.ReadAll(io.LimitReader(s.body, maxJSONBytes+1))
```

这里有字节上限和请求总期限。

`progressBy` 的首个有效事件期限仅在 SSE `Next` 读取阶段使用，普通 JSON 没有对应的进展控制。

### 最小复现及实际证据

模拟上游立即发送 200 响应头并 Flush，随后保持连接且不发送正文。

| 模式 | 读取结果 |
|---|---|
| SSE | 约 25 秒后触发进展超时 |
| JSON | 约 27 秒后随父 Context 超时 |

两种模式共收到两次实际 POST。

### 影响范围

多个异常慢供应商请求可能长期占用全部 32 个普通 JSON 并发槽，导致正常请求被快速拒绝。

当前最长仍受 120 秒总期限约束。

### 建议修复

根据普通非流式模型的实际延迟分布，明确首正文、正文读取和请求总期限之间的关系。

普通 JSON 同样应具有可取消的独立读取期限，超时后保留 `PossiblySent / CostUnknown` 证据。

### 建议回归测试

- 成功响应头后完全不返回正文。
- 少量正文后永久停顿。
- 持续发送极少量字节。
- 达到并发槽上限后取消所有请求。
- 验证槽能够全部恢复并继续接受正常请求。

---

# 7. 待验证风险清单

以下事项具有明确的代码依据或集成依赖，目前缺少完整证据，未直接认定为已经发生的 Bug。

| 风险 | 代码依据 | 当前判断 | 后续验证 |
|---|---|---|---|
| 同一 Attempt 被重复主动发送 | [adapter.go:109–135](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L109) | 两次主动 Open 会产生两次接收 | G08 保证 BeginSend 唯一授权 |
| 跨租户或部署凭证误选 | [adapter.go:33–42](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L33) | Adapter 固定凭证，租户授权依赖外层 | 多租户、多凭证交叉集成测试 |
| 真实供应商返回额外元数据 | [decode.go:63–68](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L63) | 严格拒绝未知字段 | 使用授权、脱敏的真实协议样本 |
| 供应商返回模型版本名与配置名不同 | [decode.go:72–78](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L72) | 精确名称匹配 | 验证物理模型名称和版本绑定 |
| 缓存及特殊价格维度 | [types.go:91–102](/Users/Admin/Documents/l-ai-gateway/internal/domain/types.go#L91) | 当前只有两类 Token 价格 | 验证实际部署价目 |
| 输入与输出合计超过上下文 | [adapter.go:64–73](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L64) | 已检查输出，完整输入估算由上层负责 | 模板及系统消息的输入上界测试 |
| 高并发 SSE 连接增长 | [client.go:51–60](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L51) | 无主动连接数上限 | 文件描述符、内存及准入压测 |
| 慢消费者影响上游进展计时 | [stream.go:68–96](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L68) | 消费时间会占用进展期限 | 联合 G07 慢写及背压验证 |
| 长期 Goroutine 或 Timer 增长 | [stream.go:65–81](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L65) | 当前短期测试未发现泄漏 | 重复取消后的资源回落测试 |
| HTTP Trace 记录敏感头 | [client.go:110–114](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L110) | 内部 Trace 可以观察授权头 | APM、日志脱敏专项测试 |
| 供应商没有请求 ID | [client.go:67–73](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L67) | 安全过滤后可能为空 | 对账可关联性验证 |
| HTTP/2 出站重放 | [client.go:47–52](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client.go#L47) | 当前显式排除 | 未来启用前专项验证 GOAWAY |

### 额外协议兼容性结果

补充测试在上游响应的顶层加入 `obfuscation` 元数据字段，当前解码器返回 `UnsupportedCapability`，没有成功终点。

这证明了严格未知字段策略的实际行为。没有访问真实供应商，无法据此断言指定真实模型一定会出现兼容性故障。

后续应明确区分可以安全忽略的纯元数据和会改变业务语义的未知字段，并使用明确允许列表。

---

# 8. V16–V18 验收矩阵

验收依据为 [tests/acceptance.csv 第 17–19 行](/Users/Admin/Documents/l-ai-gateway/tests/acceptance.csv#L17)。

| 验收项 | 真实 HTTP | 物理接收计数 | 核心断言 | 本次结果 |
|---|---|---|---|---|
| V16 多条 usage、空 choices、延迟 DONE | 是 | 1 | 快照 4→5，去重，只返回一个 End | 既有测试通过，扩展用例发现缺陷 |
| V17 307/308 | 是 | 原站 1，目标站 0 | 禁止自动重定向 | 通过 |
| V17 复用连接中断 | 是 | 两个逻辑请求共 2 次 | 无第三次接收，费用未知 | 通过 |
| V18 usage 前断流 | 是 | 1 | 无 End，Usage 为空，费用未知 | 通过 |
| V18 usage 后缺少终点 | 是 | 1 | 保留快照 5，不补 End | 通过 |

## V16

测试位置：

- [adapter_test.go 第 58–112 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter_test.go#L58)
- [stream_test.go 第 17–79 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream_test.go#L17)

已有测试同时使用了真实 HTTP 和 `testing/synctest`。

真实 HTTP 测试覆盖中文跨字节拆分、多事件合并、空 choices、重复 usage 和物理接收次数。

同步测试使用 `io.Pipe` 和虚拟时间，验证 Finish 后尚未收到 DONE 时读取仍然阻塞。

测试设计合理。

仍需增加快照回退、最终快照与早期快照相同，以及事件交付期间取消的场景。

## V17

测试位置：

- [client_test.go 第 17–69 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/httpclient/client_test.go#L17)
- [http_test.go 第 23–63 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/http_test.go#L23)

使用独立的 HTTP 接收端验证重定向目标零访问，通过实际连接复用记录验证发生了复用。

现有断言能够发现非预期的第二次物理请求。

仍建议增加直接操控空闲 TCP 连接失效、请求写入前后竞态和大请求体中断的持久回归测试。

## V18

测试位置为 [adapter_test.go 第 114–150 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter_test.go#L114)。

已有测试通过真实 HTTP 返回缺少终点的 SSE，验证：

- 上游接收恰好一次。
- 至少交付了一个正文事件。
- 没有成功终点。
- 执行状态为 `Executed`。
- 成本状态为 `CostUnknown`。
- 金额为空。
- 有 usage 时保留已经确认的快照。
- 缺少 usage 时不补零。

此外，[http_test.go 第 175–215 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/http_test.go#L175) 通过 G03 回环上游覆盖分片、合并、超大事件、断链及缺失用量场景。

G03 的 [server.go 第 139–149 行](/Users/Admin/Documents/l-ai-gateway/internal/testprovider/server.go#L139) 在请求路由匹配之后、请求正文解析之前增加物理接收计数，能够提供独立的接收证据。

这部分具备真实网络验证价值。

---

# 9. 实际测试执行结果

## 9.1 仓库及计划检查

| 命令 | 退出码 | 结果 |
|---|---:|---|
| `git status --short` | 0 | 存在原有未提交修改 |
| `git branch --show-current` | 0 | `main` |
| `git rev-parse HEAD` | 0 | `4ae2cc81676abd9bc9f9fc8db0647ae6b00c1ba6` |
| `git log --oneline -20` | 0 | 当前共 8 条提交记录 |
| `python3 tools/plan.py check` | 0 | 20 张卡、57 个场景、2 项人工验收 |
| `python3 tools/plan.py status` | 0 | G08 等待 G03 至 G07 |
| `git diff --check` | 0 | 未发现已跟踪差异的空白错误 |

计划检查明确输出未运行网关测试。

另外，G06 源码尚未被 Git 跟踪，因此 `git diff --check` 的成功无法覆盖全部 G06 新增文件。

## 9.2 Go 静态检查及 Race 测试

使用本地工具链和已有依赖，关闭模块代理下载。

```bash
export GOPROXY=off
export GOTOOLCHAIN=local

go vet ./internal/provider/...
go test -race -count=3 ./internal/provider/...
```

| 命令 | 退出码 | 结果 |
|---|---:|---|
| `go vet ./internal/provider/...` | 0 | 通过 |
| `go test -race -count=3 ./internal/provider/...` | 0 | 通过 |

最后一次复跑结果：

```text
ok  github.com/luzhuzai/l-ai-gateway/internal/provider/httpclient  1.718s
ok  github.com/luzhuzai/l-ai-gateway/internal/provider/openai      2.462s
ok  github.com/luzhuzai/l-ai-gateway/internal/provider/sseparse    1.562s
```

另外执行了针对性测试。

```bash
go test -race -count=1 -v \
  -run 'TestV1[678]|TestLoopbackProvider|TestCancelAndClose|TestHTTPSWithH2CapablePeer|TestStatusIsNotCostProof' \
  ./internal/provider/httpclient \
  ./internal/provider/openai
```

退出码为 0。

TLS 测试实际协商结果为 HTTP/1.1，验证链存在，ALPN 没有协商 H2，物理接收次数为 1。

## 9.3 补充受控验证

补充验证使用仓库外临时程序，以只读方式引用现有模块。所有 HTTP 通信均使用本机回环地址及合成数据。

| 测试 | 实际结果 |
|---|---|
| 首帧 UTF-8 BOM | **复现正文静默丢失** |
| Token 快照回退 | **复现异常回退仍成功结束** |
| Token 快照清零 | **复现 5→0 仍成功结束** |
| 早期快照与相同最终快照 | **确认最终确认信息无法区分** |
| JSON 完成后立即取消 | **复现用量及执行证据丢失** |
| SSE 同帧事件之间取消 | **复现已解析用量丢失** |
| TCP 连接失败 | 未执行及零费用 |
| TLS 握手失败 | HTTP 接收 0 次 |
| 上游读取 0、1、全部正文后断开 | 各接收 1 次，费用未知 |
| HTTP 429 | 接收 1 次，费用未知 |
| 同一 Client 并发取消隔离 | 一路取消，另一路成功 |
| 同一 Attempt 主动 Open 两次 | 接收 2 次 |
| 普通 JSON 慢正文 | 等待父 Context 超时 |
| 大事件缓冲区存活配额 | 确认配额仅覆盖组装阶段 |
| int64 最大 Token | 合法值接受 |
| int64 溢出 Token | 拒绝 |
| 空行、心跳、空 data | 正常处理 |
| 非法 JSON | 中断，无成功终点 |
| 新增未知响应字段 | `UnsupportedCapability` |

临时验证程序均已退出并由临时目录机制清理。探测程序正常退出表示完成了观察，表中明确标注的异常仍然成立。

## 9.4 未执行项目

- 真实付费模型调用。
- 外部真实供应商协议联调。
- PostgreSQL 实库账务联调。
- G08 HTTP/2 完整请求链路。
- G08 的 `make e2e-h2`。
- 出站 HTTP/2 GOAWAY 故障注入。
- 生产并发容量测试。
- 完整 Benchmark、CPU Profile、Heap Profile。

这些项目没有被计入通过结果。

---

# 10. G08 集成前必须解决的问题

## 10.1 阻塞项

| 顺序 | 必须解决 | 最低放行条件 |
|---:|---|---|
| 1 | G06-P1-001 执行及账务证据丢失 | 上游完成后取消仍能获得可信执行、用量及完整性证据 |
| 2 | G06-P1-002 快照可信度 | 异常回退不能进入可信结算，最终确认语义可以表达 |
| 3 | G06-P1-003 BOM 丢失正文 | 首个正文完整交付，跨字节 BOM 回归通过 |
| 4 | G02 公共端口影响评估 | 明确取消、投递失败与上游终结证据的传递契约 |
| 5 | 正式前置卡状态 | G03、G04、G05、G06、G07 按项目流程完成验收 |

其中前三项必须有实际修复和新增回归测试。

第 4 项涉及共享接口，应协调 G02、G06 和 G08 的契约，避免由 G08 通过推测事件顺序补齐缺失的执行证据。

## 10.2 G08 必须遵守的集成边界

根据 [tasks/G08.md](/Users/Admin/Documents/l-ai-gateway/tasks/G08.md) 及当前源码，建议在 G08 集成时将以下条件作为明确断言。

- 每个逻辑请求在 M1 最多一个 Attempt。
- 只有确认成功的 `BeginSend` 才允许调用一次 `Open`。
- `BeginSend` 结果不明确时禁止调用模型。
- Adapter 按部署及凭证配置复用。
- 模型、物理部署、权限及价目来自服务端快照。
- 不能将最后一个 UsageEvent 无条件转换为 `VerifiedUsage`。
- 费用未知时保留预占并进入 PENDING。
- 取消上游与最终结算使用不同的 Context。
- 同一请求只有一个终结者和一个响应写入者。
- 已经确认的上游完成事实不能被后续客户端断开覆盖。
- 持久化成功后才允许向下游交付成功终点。
- 真实 PG、模拟供应商接收次数和网关请求状态必须能够相互核对。

这些内容是后续集成约束，本次没有开始 G08 开发。

---

# 11. 后续优化建议

## 11.1 减少重复请求编码

[adapter.go 第 104–106 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/adapter.go#L104) 的 `Validate` 调用完整 `encode` 并丢弃结果。

`Open` 在第 130 行再次调用 `encode`。

因此，标准的预校验加实际调用路径会重复完成：

- 消息遍历。
- UTF-8 校验。
- DTO 构造。
- JSON Marshal。
- 请求大小检查。

建议评估在同一不可变 Intent 和 Candidate 下，复用经过校验的出站请求表示。

该优化必须保持单次发送语义，不能重新引入 `GetBody` 或其他隐式重放路径。

## 11.2 降低响应 JSON 重复解析成本

[wire.go 第 16–71 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/wire.go#L16) 在正式解码前已经完成一次协议扫描，包括：

- UTF-8 校验。
- 转义及 UTF-16 代理对检查。
- JSON Token 遍历。
- 重复键 Map 检查。
- 嵌套深度检查。

[decode.go 第 59–68 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/decode.go#L59) 又通过 `encoding/json` 完成结构体解码。

这里存在重复扫描和反射解码成本。

当前严格检查对资金数据具有实际价值。建议先建立 Benchmark，再评估能否在保留重复字段拒绝、整数精度和 Unicode 正确性的前提下减少扫描次数。

## 11.3 SSE 分配与 Buffer 复用

补充独立分配测量采用 78 字节的合成 SSE 事件，预先建立 Reader，使用 `testing.AllocsPerRun(1000)`。

| 测量范围 | 实测结果 |
|---|---:|
| `sseparse.Reader.Next` | 2.00 allocations/run |

这个数字仅覆盖 SSE 分帧器。

没有包含以下开销：

- HTTP 网络读取。
- JSON DTO 解码。
- 领域事件构造。
- Context 和 Timer。
- 下游写入。

当前 `frame` 为每个事件重新建立字节缓冲区，扩容时复制已有内容。

建议评估小帧缓冲区复用和减少事件队列分配，同时严格限定缓冲区所有权及存活期。超大缓冲区不宜长期留在通用池中。

## 11.4 Context 和 Timer

[stream.go 第 68–72 行](/Users/Admin/Documents/l-ai-gateway/internal/provider/openai/stream.go#L68) 在每轮需要读取新事件时创建新的截止 Context，并注册 `AfterFunc`。

高频、小事件模型可能产生可观的对象分配。

建议先对以下项目分别测量：

- 每事件分配次数。
- 每事件分配字节。
- Timer 创建与取消成本。
- 无正文心跳流的 CPU 使用情况。
- 慢消费者下的取消响应时间。

现有证据不足以给出 CPU 占比或优化后的吞吐量预测。

## 11.5 连接池与容量

建议在固定配置下测试 16、32、64、128 和更高并发度，分别记录：

- 活跃连接数。
- 空闲连接数。
- 复用率。
- Dial 等待时间。
- TLS 握手频率。
- 首个有效正文延迟。
- P95、P99 请求时延。
- 文件描述符峰值。
- Goroutine 基线及回落时间。
- 堆内存峰值。
- JSON 并发槽及 SSE 扩容槽拒绝次数。

根据实测结果确定连接池和部署并发配置，避免直接将无限活跃连接用于生产。

## 11.6 协议扩展性

当前已经具备独立的 HTTP 客户端、通用 SSE 分帧器、领域事件和供应商解码器，基本分层合理。

后续建议继续保持以下边界。

| 层次 | 负责内容 |
|---|---|
| HTTP Transport | 连接、TLS、请求发送、网络证据 |
| SSE Parser | 字节流分帧和大小约束 |
| Provider Adapter | 供应商协议、结束语义、用量可信度 |
| Domain | 执行事实、费用证据、状态机 |
| Engine | 唯一发送、取消、交付和唯一终结 |
| Ledger | 预占、结算、待核对及冲正 |

当前版本没有实现多模态、工具调用和其他供应商适配器，符合本卡的文本 Chat 范围，本次未将这些功能缺失列入问题。

---

# 最终审查结论

## **BLOCK**

**G06 目前不满足进入 G08 集成开发的条件。**

HTTP 出站隔离、重定向防护、连接复用失败处理及常规取消机制已经通过较充分的受控验证。

阻塞集成的核心原因是以下三个已经复现的问题。

1. 上游完成后的客户端取消可能丢失已获得的执行及费用证据。
2. 异常累计用量能够回退至零并正常结束，最终快照可信度无法可靠表达。
3. SSE 首帧带 UTF-8 BOM 时可能静默丢失正文，同时返回成功。

建议先完成三项 P1 修复、共享端口契约确认和对应回归测试，再重新进行 G06 放行审查。

**本次审查未修改仓库业务代码、测试代码、配置、开发报告或任务进度，未启动 G08 开发，未调用真实付费模型，未访问未经授权的外部服务。**
````

</details>
