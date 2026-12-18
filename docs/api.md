## 06　API 契约与业务 Agent 调用示例

### 支持范围

`contracts/openapi.yaml` 是待实现的验收契约。第一条开发链路只接文本 Chat，随后接入任务治理。两种传输入口共享同一套认证、幂等与计费逻辑。任务接口只能控制通过该网关登记的调用。

| 接口 | 调用者意图 | 成功响应 |
|---|---|---|
| `POST /v1/chat/completions` | 按逻辑模型别名生成文本 | 200 JSON 或 SSE |
| `POST /gw/v1/tasks` | 声明一次多步任务的总额度和截止时间 | 201，返回任务快照 |
| `GET /gw/v1/tasks/{task_id}` | 查看步骤、并发及尝试次数 | 200，返回当前快照 |
| `POST /gw/v1/tasks/{task_id}/cancel` | 关闭新准入并通知已有执行者 | 202 取消中，200 已终止 |
| `GET /gw/v1/requests/{request_id}` | 按逻辑请求查各次调用与账务状态 | 200，返回元数据 |

使用 `Authorization: Bearer` 网关凭据，租户、项目及主体由服务端绑定。所有 POST 要求 `Idempotency-Key`。SDK 在创建逻辑操作时生成一次高熵键，先持久化操作标识及键，重连时复用。关闭底层隐式重试。网关只兼容 Chat 的文本子集，标准 SDK 需通过自定义头或薄封装满足此严格模式。

`model`、`messages`、`max_completion_tokens` 必填。仅接受 system、user、assistant 的字符串内容。省略 `stream` 等同 false。单次调用可省略两个关联头。执行任务时 `X-Task-Id` 与 `X-Step-Id` 必须成对提供，步骤 UUID 在任务内唯一。建议给业务 Agent 颁发强制关联任务的凭据，否则客户端可省略关联头绕开任务级限制。相同任务的下一步由运行时自行带上必要历史，网关不保留对话正文。

### 走通一个有成本上限的任务

示例假设本地已设置测试环境的 `GW` 和 `GW_KEY`，使用 Bash、curl 与 Python 3。领域示例为周报摘要，预算为 0.025 美元，最多 6 步、2 路并发、全任务累计 8 次尝试。创建任务只定义上限，每次模型尝试独立预占。请在目标服务实现后使用，验收环境将别名指向可控上游。

```bash
set -eu
: "${GW:?请设置网关地址}" "${GW_KEY:?请设置测试凭据}"
new_id() { python3 -c 'import uuid; print(uuid.uuid4())'; }
auth=(-H "Authorization: Bearer $GW_KEY")
json=(-H 'Content-Type: application/json')
create_key=$(new_id)
deadline=$(python3 -c 'from datetime import datetime,timezone,timedelta; print((datetime.now(timezone.utc)+timedelta(minutes=5)).isoformat(timespec="seconds"))')
body=$(printf '{"budget_nanos":25000000,"max_steps":6,"max_parallel":2,"max_attempts":8,"deadline_at":"%s"}' "$deadline")
task=$(curl -sS --fail-with-body "${auth[@]}" "${json[@]}" \
  -H "Idempotency-Key: $create_key" -d "$body" "$GW/gw/v1/tasks")
task_id=$(printf '%s' "$task" | python3 -c 'import json,sys; print(json.load(sys.stdin)["task_id"])')
step_id=$(new_id)
chat_key=$(new_id)
curl -sS -i -N "${auth[@]}" "${json[@]}" \
  -H "Idempotency-Key: $chat_key" \
  -H "X-Task-Id: $task_id" -H "X-Step-Id: $step_id" \
  -d '{"model":"chat-standard","messages":[{"role":"user","content":"为项目周报写一句摘要"}],"max_completion_tokens":128,"stream":true}' \
  "$GW/v1/chat/completions"
```

从响应头记录 `X-Request-Id`。Chat 正文的 `id` 只用于生成结果标识。使用原响应头 UUID 设置 `request_id` 后查询。多步运行时在并行分支共享任务 ID，每步生成独立的步骤 ID 和键。下例结束整个任务，若要验证在途取消，可由并发控制线程在首个有效事件后发出同一取消操作。

```bash
curl -sS "${auth[@]}" "$GW/gw/v1/requests/${request_id:?请设置原请求标识}"
curl -sS "${auth[@]}" "$GW/gw/v1/tasks/$task_id"
cancel_key=$(new_id)
curl -sS -i -X POST "${auth[@]}" -H "Idempotency-Key: $cancel_key" \
  "$GW/gw/v1/tasks/$task_id/cancel"
```

`CANCELLING` 已禁止新调用。重复取消只读取现状。截止后进入 `EXPIRED`，`COMPLETED` 留给后续显式完成接口。终止本地任务不等于供应商免单。取消一条聊天流仅影响该请求，取消整项任务需要显式调用任务接口。

### 流式提交与异常处理

网关解析首段非空文本或合法结束原因后提交 HTTP 200。角色片段、空心跳和单独的用量记录不能触发提交。SSE 以空行分隔事件，数据帧可跨网络读操作。客户端按事件解析，正常终止必须有结束原因及 `[DONE]`，中间允许独立的用量事件。缺少实际用量时按待核对处理。示例为已返回部分内容后中断。

```text
data: {"id":"chatcmpl-example","object":"chat.completion.chunk","created":1797552000,"model":"chat-standard","choices":[{"index":0,"delta":{"content":"本周"},"finish_reason":null}]}

event: error
data: {"error":{"type":"upstream_error","code":"upstream_interrupted","message":"上游响应中断","request_id":"018f9c20-1111-7111-8111-111111111111"}}

```

发出错误事件后关闭流，不补完成标记。断网时可能连错误帧都无法写出，客户端遇到不完整结束同样按失败处理。保留已有文本并标注未完成，查询原请求。禁止将新结果拼接至旧内容，禁止据此直接执行工具。

| 提交前状态 | 示例错误码 | SDK 行为 |
|---|---|---|
| 400 / 413 / 422 | `invalid_request` / `payload_too_large` / `unsupported_capability` | 修正参数，禁止静默丢字段 |
| 401 / 403 / 404 | `unauthorized` / `forbidden` / `not_found` | 核验凭据及权限，跨主体读取统一 404 |
| 409 | `request_exists` / `task_exists` | 同键同摘要，从 error.request_id 或 error.task_id 查询原操作，不重放正文 |
| 409 | `idempotency_conflict` / `step_conflict` / `task_closed` | 同键异体、同一步换键、任务已关闭均终止该提交 |
| 429 | `budget_exceeded` / `task_limit` / `rate_limited` | 预算耗尽后停止规划。临时限流参考 Retry-After，不得自动换键 |
| 502 / 503 / 504 | `upstream_failure` / `unavailable` / `deadline_exceeded` | 按已知 ID 查状态，结果不明时不新增调用 |

网络故障导致拿不到原 ID 时，去重有效期内仅允许用**原键、相同关联头、相同请求体**恢复指针，创建任务也必须复用原截止时间。在未登记请求时这次提交可能真正执行，已放弃的操作不得借此查询。过期或去重记录无法确认时转人工核验。查询接口不保存也不恢复已生成内容。`attempts[]` 分别给出执行状态、账务状态、原始预占额 `reserved_nanos` 和可得的 `usage`。仅在 `SETTLED` 时返回已确认的成本 `charged_nanos`，缺失不能视为零。

### 下一阶段的工具协议

第二期引入 `tools`、`tool_calls`、`role=tool`、`tool_call_id` 与 JSON Schema。先验证模型和备用路由的能力，再允许发起请求。运行时按调用索引拼接参数，收到完整结束标记后校验结构、权限与业务操作唯一键。副作用工具由运行时执行并保存结果，回填时建立新步骤。Responses API 另行定义事件映射，不在本契约中暗示兼容。
