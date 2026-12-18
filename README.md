# L-AI Gateway 开发启动包

这里是可放进新 Git 仓库的设计与 Codex 任务包。没有预先生成网关服务。先读 [Codex 操作手册](docs/codex.md)，它包含首轮原文、命令、分支和人工审查步骤。直接在本目录执行以下离线检查，使用 Python 3.9+ 标准库。

```bash
python3 tools/plan.py check
python3 tests/check_examples.py
python3 tools/plan.py status
python3 tools/plan.py prompt G01
```

在首次打开的 Codex 会话中输入「请读取 AGENTS.md 与 tasks/G01.md，只实施 G01。写代码、真实测试和 reports/G01.md，运行 make check、make smoke，列出实际结果及未跑项。不提交，不推送，不改进度。」

## 文件导航

| 入口 | 内容 |
|---|---|
| [架构](docs/architecture.md) · [路由与流控](docs/routing.md) | 代码所有权、状态与执行顺序、重试、模型转换 |
| [API](docs/api.md) · [用量与账务](docs/ledger.md) · [业务 Agent](docs/agent-runtime.md) | curl、预算、步骤、工具边界 |
| [接入与运维](docs/operations.md) · [验证](docs/benchmark.md) | LQUIC、灰度、排障、压测 |
| [Codex 开发流程](docs/codex.md) · [依据](docs/references.md) | 从第一个提交到上线门槛 |
| [OpenAPI](contracts/openapi.yaml) · [PostgreSQL](contracts/ledger.sql) · [对账查询](contracts/reconcile.sql) · [测试配置](examples/policy.json) | 设计草案，未在真实供应商和 PG 上运行 |
| [卡片索引](tasks/index.json) · [验收矩阵](tests/acceptance.csv) | 20 张独立任务卡，57 个待落地用例。G01 到 G17 为主线，G18 到 G20 按需 |
| [报告模板](templates/report.md) · [审查](prompts/review.md) · [修复](prompts/fix.md) · [整合](prompts/integrate.md) | 建议每张卡开独立实现和审查会话 |

`tools/plan.py` 只负责生成指令、依赖检查和记录负责人已作出的验收决定。它不调用 Codex、不发网络请求、不提交代码。`tests/check_examples.py` 只检查设计中的数值样例，不能代替真实网关测试。执行脚本时请位于套件根目录。不要把进度登记误当成自动验收。
