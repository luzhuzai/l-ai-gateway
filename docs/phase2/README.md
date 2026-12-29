# L-AI Gateway 二期设计与 Codex 工作包

2026-12-28 · 与一期独立，不改动原项目。不接真实模型供应商，不开展容量验证，不进行真实收付款。所有命令在解压后的根目录执行。

## 建议打开顺序

1. `project-plan.md` 为完整方案。另附 HTML 版可使用路由模拟器和单卡复制按钮。
2. `console-demo.html` 是离线产品原型。选「开放平台」切换五种调用，确认一次模拟请求后查「请求追踪」和「账单与支付」。切换「运营预览」比较模拟渠道。演示丢弃刷新前数据，不接收真实 Key。原型是局部选路示例，规划器为另一个两渠道批量算例。
3. `research/` 是研究索引，包括一期项目快照、二期参考链接、历史检索和 G01–G20 项目验收记录索引。
4. `contracts/` 是 G22 草稿。建议核对一期现有接口后再决定迁移和端口。`planner/` 是可以单独运行的 G44 小型参考求解器。
5. `cards/` 是 G21–G48 可复制任务及 V58–V141 验收矩阵。可复制 G21.md 开始，保留项目现有 tools/plan.py 与 progress。每卡完成后用新会话做独立 review。

```bash
python3 cards/plan.py check
python3 cards/plan.py status
python3 cards/plan.py prompt G21
python3 cards/plan.py review G21
```

任务工具仅需 Python 3.9+ 标准库。下面是复现接口结构检查和优化算例的可选独立环境，使用 Python 3.11 或更高版本。依赖从使用者批准的源获取。

```bash
python3 -m venv .venv
.venv/bin/python -m pip install PyYAML jsonschema -r planner/requirements.txt
.venv/bin/python contracts/check.py
.venv/bin/python planner/solve.py
.venv/bin/python planner/solve.py --integer
.venv/bin/python -m unittest discover -s planner -v
```

## 给 Codex 的第一条消息

```text
在当前 l-ai-gateway 项目中读取仓库 AGENTS.md 和所附二期工作包 project-plan.md、cards/G21.md 及 cards/acceptance.csv。只执行 G21 的基线对照，保留未提交文件，不批量执行后续卡。使用本地模拟模型，只做功能验证，不做真实模型供应商接入、容量或长稳验证，不实际扣款。核对一期三元身份、静态密钥迁移、幂等、Claim、单次发送、历史 USD 成本、配置版本及现有 SDK。报告可复用项、所需增量合同、真实测试命令、缺失证据与 G22 风险。只写 G21 报告，不提交推送，不改 progress 或自动 accept。
```

## 证据边界

本工作包交付方案、草案、原型、研究资料、规划示例及后续开发任务。没有在产品仓库实现二期服务。已完成的检查覆盖任务编号和依赖、契约示例与字段、模拟器逻辑及独立求解器。84 个场景是产品验收计划，并未在项目运行。没有商户入网、收单或生产环境结论。
