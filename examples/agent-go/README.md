# 用 Go SDK 运行一个受限任务

在仓库根目录运行。仅对接已配置合成上游的隔离网关。设置 `GW` 为受信 HTTPS 源、`GW_KEY` 为有任务管理和请求查询权限的测试凭据。使用私有 CA 时将 `GW_CA_FILE` 指向 PEM 文件。不要在命令行、日志或版本库写入凭据。

```bash
go run ./examples/agent-go -state "$HOME/.agent-example-01" -h3
```

省略 `-h3` 时只用 H2。启用后共用同一主机和端口，仅有明确的建连失败证据才回退。示例创建限额 25,000,000 USD nanos、最多 6 步、并发 2、尝试 8、期限 5 分钟的任务。先规划，再并行处理两份固定的合成资料，最后汇总。程序查询请求状态，并在退出时显式取消任务和读取快照。取消中仍可能有在途尝试。任务取消不代表免单。

`-state` 必须是本次新建的目录。样例拒绝覆盖既有运行。计划、步骤 UUID、提交前的操作记录和提交后的审计分别保存。标准输出为 JSON 行，时间差单位为纳秒。`ttft_ns` 只在解析到非空文本时出现。示例不打印或落盘输入、模型输出、凭据和原始幂等键。目录里仍有受控业务标识，应按应用保留策略保护和清理。

## 集成与恢复

- 共享一个 `sdk.Client`，退出时调用 `Close`。用单次调用的 Context 取消该流。需要增量文本时用 `DoStream`，回调应快速返回。只有调用无误且 `CanContinue()` 为真时才能继续业务流程。模型结果本身不授予工具权限。
- `PrepareCreate`、`PrepareChat`、`PrepareCancel` 固定操作 ID 和请求。并行分支各用新的步骤 UUID，单次无任务的 Chat 同时留空两个 ID。发送前持久化 `op.Checkpoint()`。应用另行持久化最终决定，确保每项未决操作只有一个恢复者。
- 已有 ID 就用 `GetRequest` 或 `GetTask`。`request_exists`、`task_exists` 在返回的 Result 中给出原操作指针。`ResponseID` 只标识本次响应。`step_conflict` 和 `idempotency_conflict` 应停止。查询无法找回文本。即使服务端已结算，客户端收到的残片仍然是 `Partial`。
- 用 `errors.Is(err, sdk.ErrUnknownID)` 判断原操作是否仍未决。恢复遇到 503 或读取 409 正文超时时，`RequestID` 保持为空，不能用本次 `ResponseID` 查询原请求。仍可用 `errors.As` 读取 `*sdk.APIError`，用 `errors.Is` 检查超时。
- 若业务已放弃，调用 `op.Abandon()` 并把决定持久化。只有仍希望执行且确认去重窗口有效时，才显式调用同一操作的 `op.Recover(ctx)`。若原提交未登记，这次可能实际执行。示例默认停止，不自动恢复。
- 进程重启后，用 `client.Restore(record, original)` 校验记录，然后按上述条件决定能否恢复。`original` 必须为原 `ChatInput`、带原绝对截止时间的 `TaskInput` 或取消操作的 `nil`。应用须从授权数据源取得完全相同的输入。示例本身不保留生成的中间文本。凭据轮换、网关源变化、缺少原文、已取消、去重窗口不明或记录不完整时转人工核对，禁止换键重发。

在没有网关配置时，可以直接运行隔离的样例测试。

```bash
go test -race -count=1 -run '^TestAgentWorkflow$' ./test/e2e/sdk
```
