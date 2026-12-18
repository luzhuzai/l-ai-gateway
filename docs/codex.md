# 用 Codex 开发 LQUIC AI 网关

## 11　从一个新仓库开始

用一个单独的 Git 仓库开发，保留 LQUIC 作为依赖。下述流程适用于你自己负责评审和合入、Codex 分卡编码的情形。启动包包含合同、任务和校验工具。Go 服务、Makefile 和 CI 是第一轮需要 Codex 交付的内容。

### 第一次打开工程

1. 解压套件，将包含 AGENTS.md 的目录直接作为新仓库根。已有仓库请先比对现有文件再合并，不能覆盖原有规则。模块名暂定 `github.com/luzhuzai/l-ai-gateway`，若你已经命名，只需在首次会话注明。
2. 在新目录里运行下列命令。命令使用 Bash、Python 3.9+ 和 Git。第二个代码块只用于确认内容后建立本地初始提交。工程阶段准备 Go 1.26 或经验证的兼容工具链、make、可跑 race 的编译环境、隔离 PostgreSQL 16、受信模块源及本地 TCP/UDP。G01 暂不依赖 PG 和 LQUIC。
3. 在 Codex 中打开仓库根目录，将下方的首轮指令发给一个实现会话。桌面或 IDE 直接引用仓库文件。CLI 环境可使用更下方的非交互命令。两种方式择一，避免同一任务重复执行。

```bash
cd l-ai-gateway
python3 tools/plan.py check
python3 tools/plan.py status
python3 tools/plan.py prompt G01
```

```bash
git init -b main
git add AGENTS.md README.md contracts docs examples prompts tasks templates tests tools
git diff --cached --stat
git commit -m "docs: establish gateway design, contracts and Codex tasks"
git switch -c codex/G01
```

**第一条直接粘贴到 Codex 的指令**

```text
请从当前独立的网关仓库开始，只实现 G01。
先读 AGENTS.md 和 tasks/G01.md，执行 python3 tools/plan.py check 与 status。
检查 go version、git 状态和工具链。简述目录变化与测试办法后立即动手。
交付可运行的 Go 骨架、真实健康检查、优雅退出、Makefile、CI 和报告。
运行 make check、make smoke、git diff --check，按 V01、V02 留下证据。
不要提前接真实模型或改 LQUIC。遇到环境问题请保留原错误并完成其他可验证工作。
不要提交、推送、修改 progress 或自动开始 G02。
```

### 用 CLI 生成和执行任务

```bash
# 在仓库根目录，确认目标分支、已登录 Codex、检查本机帮助
codex exec --help
card=G01
task_prompt=$(python3 tools/plan.py prompt "$card") &&
  printf '%s\n' "$task_prompt" | codex exec --sandbox workspace-write -
```

先生成成功才调用 Codex，避免前置缺失时空输入。工作区的网络、数据库和缓存权限由当前环境决定；依赖受限时使用已认可的模块缓存与隔离 CI，在报告里列出未验证项。只读评审可使用第二个新会话，给出基线哈希，尤其是有未提交的新文件时。

```bash
card=G01
review_prompt=$(python3 tools/plan.py review "$card") &&
  printf '%s\n' "$review_prompt" | codex exec --sandbox read-only -
```

Codex 启动任务前读取 AGENTS.md。项目规则按工作路径分层，已有更具体的覆盖文件时检查实际生效内容。长篇设计保持在 docs/，只让每张卡引用必要章节。参考 [项目指令](https://developers.openai.com/codex/guides/agents-md/)、[CLI 非交互执行](https://developers.openai.com/codex/noninteractive/) 和 [独立工作树](https://developers.openai.com/codex/app/worktrees/)。

## 12　实施顺序与合并节奏

以下按评审批次排，不承诺固定天数。一个人使用 Codex 时，建议同时保持 2 到 3 个实现会话和一个只读审查会话。共享基础设施变化只给一个会话。先保证前一批在主干可重现，再启动下一批。

| 批次 | 任务 | 输出以及进入下一批的条件 |
|---|---|---|
| 1 | G01 → G02 | Go 工程可运行。明确状态机、错误、接线注册方式和公共端口，锁定首个 API 版本 |
| 2A | G03、G04、G05 | 可并行。合成上游、统一入口、真 PG 账本。只让 G05 改依赖、Makefile 与 CI |
| 2B | G06、G07 | 可并行，可在 2A 空出会话后开始。接收与发送 SSE 各有独立测试 |
| 3 | G08 → G09 | 负责人顺序整合。H2 真实连接、查询、异常恢复、流水核对。达到首个本地闭环 |
| 4 | G10、G11、G13 | 任务治理、策略和 H3 可独立开发。让 G13 管 go.mod，各自使用独立 app 文件 |
| 5 | G12、G14 | 先验收各自前置。双供应商切换和 Go SDK 演示可并行 |
| 6 | G15 → G16 → G17 | 组装、遥测、容量、故障演练和上线评审。外部实测未完成时保留 NO-GO |
| 按需 | G18、G19、G20 | Envoy、工具协议、传输实验。有入口审查、各自开关与基准，不阻塞默认 Go 版本 |

### 单卡交接

- **实现者**在独立分支按卡写测试、最小实现、实测和 `reports/Gxx.md`。本地动手前看工作树，不清理别人的变更。实现者没有验收权限。
- **审查者**使用 `prompts/review.md`，独立检查基线至当前差异和新增文件，将结果分为 BLOCK、NEED_EVIDENCE、READY。修复会话沿用 `prompts/fix.md`，先证明反例再重跑。
- **集成者**用 `prompts/integrate.md` 查看相邻模块假设。审核修改后，在开发分支只提交审过的文件和本卡报告。本地整合到 main，重新运行本卡命令与已具备的回归目标。若后续整合使早前测试失效，先修复再解锁新卡。
- **负责人**确认通过后在集成基线登记。脚本仅检查提交存在、祖先关系与报告中的场景编号，无法证明测试真的运行，也不会提交代码。对 BLOCKED、PARTIAL 或报告中仍缺本卡必测项的卡不要登记。

```bash
# 示例假设开发分支已完成评审并提交，且当前工作树无未处理变化
git switch main
git merge --no-ff codex/G01
make check && make smoke
# 上一条通过且核查 reports/G01.md 后，在主干手工执行
python3 tools/plan.py accept G01 --commit HEAD --reviewer owner
git add progress/G01.json
git commit -m "review: accept G01 with evidence"
python3 tools/plan.py status
git switch -c codex/G02
```

`progress` 单独提交，后续工作树从含验收记录的提交切出。不要把通过的提交变基改写掉。脚本依赖本地可读取的完整提交链。浅克隆需补齐相关历史。若代码回滚，人工检查受影响的依赖闭包，按审查流程撤回该卡和后继验收记录，保留 Git 审计历史。

### 多个 Codex 窗口如何并行

假设 G02 已验收并回到 main，执行下面的 Bash 命令。也可以使用已提供工作树功能的 Codex 客户端，各自基于相同提交创建，不要叠加两套工作树。每个窗口只打开自己的目录。

```bash
git switch main
base=$(git rev-parse HEAD)
git worktree add -b codex/G03 ../gw-G03 "$base"
git worktree add -b codex/G04 ../gw-G04 "$base"
git worktree add -b codex/G05 ../gw-G05 "$base"
git worktree list
```

各 worktree 的端口使用动态分配，不能争抢固定 443。给每个工作树单独的测试数据库或 schema，CI 用独立作业。禁止共用破坏性迁移、真实凭证和同一份本地配置。若卡片发现公共类型需修改，先交出最小差异和失败测试，集成者单开合同修订，相关工作树更新至同一基线再继续。

### 任务过大时怎样拆给 Codex

| 卡片 | 推荐在同一分支分开的会话 | 每次保留的证据 |
|---|---|---|
| G05 | ①建表与迁移验证 ②费用纯函数和预占 ③并发/崩溃/冲正 | 空库迁移与约束、金额边界、PG 事务记录，最后统一验收 |
| G08 | ①普通请求 ②首个 SSE 事件 ③取消和计费故障 | 首笔真实模拟出站、首帧时间、GET 状态和流水 |
| G13 | ①固定依赖并起真实 H3 ②并发取消 ③慢读与关闭 | 模块来源、TLS/ALPN、同一连接多流、退出后活跃数 |
| G16 | ①本机负载校准 ②跨机对照 ③长期稳定性 | 计划/实际负载、分组直方图、pprof 与机器配置 |

换会话时给出当前卡、已完成的小节、HEAD、未提交差异、失败命令和待核问题。先读上一次报告再补当前最小缺口。不得在缺前置的情况下让新窗口从头重建全仓。

## 13　哪些条件必须由负责人判断

| 决策 | Codex 交付的证据 | 通过条件 |
|---|---|---|
| 能否从 G05 进入 G08 | PG 唯一冲突、并发余额、撤销、修订与重放 | 真实 PG 执行成功，账务不变量成立 |
| 能否带真实测试 Key | 隔离出口、限制测试币种和预算、禁用重试、报警和撤销步骤 | 明确测试授权与费用上限，默认不带 Key |
| 能否开备用模型 | 语义兼容矩阵、实际出站数、价格和地区策略 | 未提交但可能执行仍然禁止重放，跨渠道能力可验证 |
| 能否启用 H3 | H2、两种 H3 对照，慢读、UDP 受阻、真实 LB 排空 | 数据支持目标客户端收益且具备回退，未达标保留关闭 |
| 能否引入 C++ | Envoy 治理需求或有符号 CPU/内存热点、额外部署和拷贝成本 | 证据支持单独部署或提取组件，保持 Go 回退路径 |
| 能否发布 | 演练记录、可复现压测和账务对账、回滚负责人 | 串租户、重复调用、未解释账差、阻断项均为零 |

### 建议的首次评审问题

- SDK 闭包收到取消后，哪个 goroutine 结束哪个上游调用，谁负责最终解冻，谁兜底？
- 如果供应商已经收到请求而网关在标记成功前崩溃，调用次数、额度和 GET 状态各是什么？
- 如果两个实例各收到同一个任务步骤但幂等键不同，数据库哪条约束保护了该步骤？
- 如果 Go 的自动重试、代理策略和 SDK 重试同时打开，真实物理调用次数如何被观测？
- 如果切换供应商会丢失工具调用关系或修改系统指令，哪一层拒绝它？

每个问题都要求负责人看到一条可复跑用例，含明确定义的输入、出站计数、状态和账务证据。
