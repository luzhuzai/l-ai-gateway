# G21–G31 · Codex 会话启动手册

先打开已包含一期工程的本地仓库。开发包全部放在 docs/phase2/。保留一期 AGENTS.md、tasks/、tools/plan.py、tests/acceptance.csv、contracts/ 和 progress/。docs/phase2/contracts/ 是输入草案，正式增量契约由 G22 写到根 contracts/phase2/。所有产品代码写回一期工程的相应目录。不要新建嵌套 Git 仓库。

## 使用顺序

1. 将 L-AI-Gateway-Phase2-Repo.zip 放在下载目录，直接把 S00 发到一期仓库根目录的 Codex 会话。使用新版即可，原包用户也能在同一提示中按旧目录映射导入。导入前检查文件，只在单独本地分支纳入资料。若想自己操作，可先在干净仓库运行下面的命令。两种方式任选一种。
2. 在 S00 返回的 G21 工作树路径中开独立开发会话 D21。以后每张卡均使用自己的目录。需要在 Codex 中打开已建好的本地目录，不要再从 main 自动克隆另一份。参考路径为仓库同级 lai-p2-worktrees/G21。
3. 开发者停写后，在该目录另开 R21 做只读复验，读取本地未提交补丁。审查结果有问题时回原开发会话修复后再复核。G22 额外分为合同提案评审与实现评审，两次审查可沿用 R22。提案评审后由负责人确认，再发送 G22 继续实施提示。
4. 仅当负责人认可变更及 Review 后，将 H21 和审查结论一起发给 S00。S00 逐卡做指定范围本地提交、集成和复测。H 提示是用户主动授权操作，仅在同意本地提交与合并时复制。检查清单包括源码、测试、新文件和报告。其他卡做法相同。
5. 在 S00 用下一批建树提示创建工作树，同批可以并行，合入串行，必须以整合后的版本重新验证。W 批次提示按推荐顺序执行；想提前调度时仅为实际依赖已经齐备的一张卡建树，不要提前宣告同批全过。
6. G31 合入后从集成目录开新的联合验证会话 F31。确认清单由负责人维护，建议记录任务、来源提交、集成提交、报告、评审结论与批准时间。--done 只是命令参数，不会保存状态，不会批准任务。不要给一期工具执行 accept G21。

## 手工导入可选步骤

以下适合 macOS 或 Linux，在干净一期仓库根执行。已由 S00 操作则跳过。仅当你明确同意创建本地分支及资料提交时执行。已存在目录或分支时先检查，不能覆盖。当前分支之后用于集成，保留 main 不变。

~~~bash
(
  set -eu
  cd "$(git rev-parse --show-toplevel)"
  test -f tools/plan.py
  test -z "$(git status --porcelain --untracked-files=all)"
  test ! -e docs/phase2 && test ! -L docs/phase2 || exit 1
  test ! -L docs
  test -f "$HOME/Downloads/L-AI-Gateway-Phase2-Repo.zip"
  python3 tools/plan.py check
  git switch -c phase2/integration
  unzip -n "$HOME/Downloads/L-AI-Gateway-Phase2-Repo.zip" 'docs/phase2/*'
  python3 docs/phase2/cards/plan.py check
  python3 docs/phase2/cards/plan.py status
  git add -- docs/phase2
  git diff --cached --stat
)
~~~

确认暂存清单只有计划资料后再执行以下步骤。

~~~bash
git commit --only -m "docs: import phase 2 design and Codex cards" -- docs/phase2
mkdir -p ../lai-p2-worktrees
git worktree add -b p2/g21 ../lai-p2-worktrees/G21 phase2/integration
~~~

## 同步和隔离

- 使用 1 个持续集成会话 S00、11 个开发或基线会话、11 个可按需开启的只读审查会话、1 个最终联合验收会话。最多同时开两个代码写入会话即可。G21 仅写盘点报告。全量会话按需创建，不要求同时常驻。
- 仅在确认旧资料已经纳入基线后创建新树。Git worktree 只继承提交，不会带上另一树尚未提交的代码、测试或未跟踪的计划。浅克隆可能导致一期历史核验失败，修复历史后再检查，不改 progress 兜底。
- 不希望本地提交时，在同一完整目录按 G21 → G22 → G23 → G24 → G26 → G25 → G28 → G27 → G29 → G30 → G31 串行执行。只导入资料，不复制会创建分支、提交、合并的 S00/W/H 提示。每次保存前后差异和新文件清单，审查用同一目录。启动句前加“我选择单树串行，沿用现有工作树，禁止提交及建树”。 
- 共享合同归 G22，前端公共入口和 npm 依赖归 G26。G24/G26 的项目读写接口需集成复验；G25/G28 的主体和报价授权也要复验。G27 和 G29 分别负责 UI 与权益事务，G30 独占引擎接线。跨界问题先交 S00 排队，由原合同负责人调整并重新确认，不能并行争写。
- 仅做模拟模型功能验证。严禁真实付费、容量或长稳验证。G31 只覆盖文档与调试台，SDK、CLI、MCP、WS 和三类支付保持各自后续卡的范围。

## 任务依赖

| 批次 | 会话 | 直接前置 | 任务 | 验收 |
|---|---|---|---|---|
| 1 | G21 | 无 | 冻结本地完整交付基线 | V58–V60 |
| 2 | G22 | G21 | 冻结二期公共契约与增量迁移 | V61–V63 |
| 3 | G23 | G22 | 建立账户、登录与个人资料服务 | V64–V66 |
| 4 | G24 | G23 | 组织、项目和最小权限体系 | V67–V69 |
| 4 | G26 | G23 | 独立门户、登录和个人中心 | V73–V75 |
| 5 | G25 | G24 | 项目密钥与即时撤销 | V70–V72 |
| 5 | G28 | G24、G26 | 商品目录、价目版本与单次报价 | V79–V81 |
| 6 | G27 | G25、G26 | 项目独立工作台、成员及 Key 管理 | V76–V78 |
| 6 | G29 | G28 | 客户账、权益批次及并发预占 | V82–V84 |
| 7 | G30 | G25、G29 | 接入客户账与供应商成本账 | V85–V87 |
| 8 | G31 | G27、G30 | 开放文档与在线调试台 | V88–V90 |

八批是整批同步建议。按直接依赖可以提前启动 G25（仅等 G24）、G29（仅等 G28）、G30（等 G25 和 G29，允许与未结束的 G27 并行）。G27 等 G25 和 G26、G28 等 G24 和 G26，两张卡满足各自前置后也可同时写不同目录。G31 必须等 G27 和 G30。


## S00　导入开发包并准备 G21

~~~text
你是 L-AI Gateway 二期的本地集成负责人 S00。本次只导入资料和准备 G21，未授权任何业务开发、推送或合并到 main。
1. 在当前一期 l-ai-gateway 仓库根目录读 AGENTS.md。运行 git rev-parse --show-toplevel、git rev-parse HEAD、git rev-parse --is-shallow-repository、git status --short --untracked-files=all、git worktree list、python3 tools/plan.py check 和 python3 tools/plan.py status。确认这是正确仓库。记录一期工程变动，保留所有用户文件，禁止 stash、reset、clean 和改 progress。若历史不足，给出原因，不伪造验收记录。
2. 优先使用我下载或提供的 L-AI-Gateway-Phase2-Repo.zip。只从压缩包内 docs/phase2/ 导入到根目录 docs/phase2/，禁止解出额外层级。若只有旧包 L-AI-Gateway-Phase2-Kit.zip，把其 L-AI-Gateway-Phase2/ 下的全部内容放入 docs/phase2/。可从当前目录或 ~/Downloads 定位。我若已手工复制则核对现有目录。拒绝绝对路径、向上跳转或符号链接。禁止覆盖已有不同文件；发现多个不一致版本时只列差异。不要将压缩包本身提交。
3. 检查 git 状态。已有无关未提交工作或冲突时，只做只读盘点和差异报告，不绕过本地修改建立旧基线。若初始工作树干净或只有已核实的导入资料，我授权你从当前已确认一期 HEAD 建立本地 phase2/integration 分支，只把核对过的 docs/phase2/ 资料暂存并做一个本地资料提交。如果分支已存在，核对归属与路径，已正确导入则复用，禁止强制重建。不得提交其他文件。
4. 在提交前后运行 python3 tools/plan.py check、python3 docs/phase2/cards/plan.py check、python3 docs/phase2/cards/plan.py status、python3 docs/phase2/cards/plan.py prompt G21。确认原任务集不变、二期28卡84项且 G21 可领取。确认 docs/phase2/cards/G21.md 在 HEAD 可见。若未通过，报告阻塞，不继续创建工作树。
5. 我授权从 phase2/integration 最新本地提交创建 p2/g21 分支与仓库同级的 lai-p2-worktrees/G21 工作树。已存在先核对，禁止覆盖。输出实际绝对路径、分支、HEAD 和下一步。不要自行启动 Codex，不执行 G21，不改任何业务代码，不接真实模型或支付，不做容量测试。
~~~

## D21　G21　冻结本地完整交付基线

~~~text
你负责 G21《冻结本地完整交付基线》。只读验证，唯一允许写入的是本卡报告，不实施代码变更。
在我指定的 G21 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g21；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G21.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。本卡没有二期前置，先盘点一期。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G21
本卡仅盘点，不改代码。ebc4711 是旧设计引用，已观察到远端 main 后续提交 20b9cad。以实际工作树、历史和本地交付记录为准，不强行回到任何旧提交。核实完整历史、未跟踪或本地独有补丁、G01–G20 验收引用、现存目录与 G22 接口冲突。列出本地 PG16、Go、Node、npm、浏览器工具和测试能力。V59 不能只跑 domain 单测，定位已有旧回执与补证的实库测试，在隔离 PG 及回环上游复核；环境缺失如实列证据缺口。报告给出可复用 API、授权 Key、Claim、预算事务、恢复、当前表、迁移次序和建议目录映射。
写入范围遵守卡片，仅本卡报告。本卡报告为 reports/G21.md，有历史则保留并写新修订。先独立核验现有断言。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V58–V60，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R21　G21 独立只读 Review

~~~text
你是 G21 的独立审查人。开发会话已停写。请进入与开发者相同的 G21 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G21.md、reports/G21.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G21。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V58 只在本地存在关键补丁 → 记录相关文件内容摘要与复现步骤，不从旧 HEAD 单独推断
V59 旧请求重放、授权后旧失败回执、取消补证 → 核对供应商实际接收与冻结、补差和稳定请求标识
V60 验收记录不全或环境缺失 → 逐项分级，不允许误记 PASS
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
git diff --stat
git ls-files --others --exclude-standard
go test -count=1 ./internal/domain/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H21　G21 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G21 当前补丁准予本地集成的情况。我授权仅对这一版 G21 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g21 仅含 G21 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G21 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G21 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## W2　S00 准备第 2 批工作树

~~~text
S00，请在仓库根核实当前 phase2/integration 和 git worktree list，确认已集成并获负责人确认的完整前置至少包含 G21。以实际提交和审查记录为准。仅当这些条件满足时，授权你从最新共同集成提交建立第 2 批的独立本地工作树，不推送、不修改源码、不执行 accept。
python3 docs/phase2/cards/plan.py status --done G21
先记录集成 HEAD，检查没有未集成的关键变更，创建仓库同级 lai-p2-worktrees 父目录。下列命令只适用于不存在的分支和空闲路径。已有工作树必须核对归属及前置版本，不能强制重建。
git worktree add -b p2/g22 "../lai-p2-worktrees/G22" phase2/integration
逐个确认绝对路径、分支、HEAD 和 docs/phase2/cards/ 文件可读。分配隔离的本地 PG16 实例或 schema、临时目录、端口、测试账号和前端缓存。测试库名受一期脚本约束时，用不同 PG 实例下的独立 gateway_ledger_test，禁止清理共享库。只返回启动目录、基线和本批安排，不自动派生开发会话。
~~~

## D22　G22　冻结二期公共契约与增量迁移

~~~text
你负责 G22《冻结二期公共契约与增量迁移》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G22 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g22；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G22.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G21，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G22 --done G21
先只读核对 docs/phase2/contracts 与一期正式契约。先交付兼容性提案、影响表、锁顺序、回滚与契约测试，独立复核获准后在同一会话继续实施共享接口、迁移、装配和依赖。不得用草案覆盖根 contracts/openapi.yaml。固定 G23 需要的最后 Owner 查询端口、G24 的公开项目字段白名单/发布撤销、G25 的撤权版本与时效目标、G26 前端调用和错误形态、G28 价目锁定、G29 同事务双账入口及 G30 对接点。为 G23–31 留各自独立注册点，明确由谁接线。跨目录改一期入口需要单列最小合同调整，禁止让两个分支一起改。
写入范围遵守卡片，contracts/phase2、migrations/phase2、docs/adr/phase2、internal/ports/phase2、cmd/console、cmd/ops、internal/app/phase2、go.mod、go.sum、test/phase2/g22。本卡报告为 reports/G22.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V61–V63，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R22　G22 独立只读 Review

~~~text
你是 G22 的独立审查人。开发会话已停写。请进入与开发者相同的 G22 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G22.md、reports/G22.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G22。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V61 带历史记录的 PG16 重复升级及回退旧应用 → 保留原标识与 USD 余额，无客户追溯扣款
V62 不同租户的父子记录拼接 → 数据库和 API 拒绝
V63 旧版 SDK 与新版服务互调 → 原字段、幂等冲突及查询指针兼容
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
go test -v -count=1 -race ./test/phase2/g22/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## C22　仅在提案已确认后继续 G22

~~~text
G22 的兼容性提案已由我确认，现授权在原卡范围内实施该版共享合同、迁移、注册入口和必要依赖。先复核提案与当前工作树一致，改动漂移时先报告差异。完成 V61–V63 以及一期兼容回归，记录每项证据。本条不等于最终验收，不允许提交、推送或启动 G23。
~~~

## H22　G22 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G22 当前补丁准予本地集成的情况。我授权仅对这一版 G22 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g22 仅含 G22 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G22 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G22 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## W3　S00 准备第 3 批工作树

~~~text
S00，请在仓库根核实当前 phase2/integration 和 git worktree list，确认已集成并获负责人确认的完整前置至少包含 G21、G22。以实际提交和审查记录为准。仅当这些条件满足时，授权你从最新共同集成提交建立第 3 批的独立本地工作树，不推送、不修改源码、不执行 accept。
python3 docs/phase2/cards/plan.py status --done G21,G22
先记录集成 HEAD，检查没有未集成的关键变更，创建仓库同级 lai-p2-worktrees 父目录。下列命令只适用于不存在的分支和空闲路径。已有工作树必须核对归属及前置版本，不能强制重建。
git worktree add -b p2/g23 "../lai-p2-worktrees/G23" phase2/integration
逐个确认绝对路径、分支、HEAD 和 docs/phase2/cards/ 文件可读。分配隔离的本地 PG16 实例或 schema、临时目录、端口、测试账号和前端缓存。测试库名受一期脚本约束时，用不同 PG 实例下的独立 gateway_ledger_test，禁止清理共享库。只返回启动目录、基线和本批安排，不自动派生开发会话。
~~~

## D23　G23　建立账户、登录与个人资料服务

~~~text
你负责 G23《建立账户、登录与个人资料服务》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G23 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g23；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G23.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G22，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G23 --done G21,G22
只实现用户身份、登录会话与资料。使用隔离 OIDC 测试端，验证 issuer、subject、state、nonce、PKCE、回调重放、退出、MFA 与恢复。组织关系从 G22 定义的端口读取，缺 G24 实现时用可控测试替身验证最后 Owner 的安全拒绝，真实组织回归登记给 G24 和集成会话。缺失授权服务时不放行。输出供 G24 和 G26 直接消费的接口及例子，不预做租户或页面。
写入范围遵守卡片，internal/iam/identity、internal/iam/session、internal/console/profile、test/phase2/g23。本卡报告为 reports/G23.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V64–V66，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R23　G23 独立只读 Review

~~~text
你是 G23 的独立审查人。开发会话已停写。请进入与开发者相同的 G23 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G23.md、reports/G23.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G23。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V64 相同邮箱但不同身份提供者 → 未经验证不会自动合并
V65 重复回调、过期验证码、全端退出后继续使用旧会话 → 拒绝并可审计
V66 唯一组织负责人请求注销 → 要求完成交接，保留依法需要的账务记录
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
go test -v -count=1 -race ./test/phase2/g23/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H23　G23 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G23 当前补丁准予本地集成的情况。我授权仅对这一版 G23 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g23 仅含 G23 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G23 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G23 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## W4　S00 准备第 4 批工作树

~~~text
S00，请在仓库根核实当前 phase2/integration 和 git worktree list，确认已集成并获负责人确认的完整前置至少包含 G21、G22、G23。以实际提交和审查记录为准。仅当这些条件满足时，授权你从最新共同集成提交建立第 4 批的独立本地工作树，不推送、不修改源码、不执行 accept。
python3 docs/phase2/cards/plan.py status --done G21,G22,G23
先记录集成 HEAD，检查没有未集成的关键变更，创建仓库同级 lai-p2-worktrees 父目录。下列命令只适用于不存在的分支和空闲路径。已有工作树必须核对归属及前置版本，不能强制重建。
git worktree add -b p2/g24 "../lai-p2-worktrees/G24" phase2/integration
git worktree add -b p2/g26 "../lai-p2-worktrees/G26" phase2/integration
逐个确认绝对路径、分支、HEAD 和 docs/phase2/cards/ 文件可读。分配隔离的本地 PG16 实例或 schema、临时目录、端口、测试账号和前端缓存。测试库名受一期脚本约束时，用不同 PG 实例下的独立 gateway_ledger_test，禁止清理共享库。只返回启动目录、基线和本批安排，不自动派生开发会话。
~~~

## D24　G24　组织、项目和最小权限体系

~~~text
你负责 G24《组织、项目和最小权限体系》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G24 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g24；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G24.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G23，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G24 --done G21,G22,G23
和 G26 并行。只写组织、项目和权限后端。完成注册后幂等开通个人租户/默认项目、成员、归属、服务账号、最后 Owner 保护、角色和项目公开资料发布/撤回授权。以字段白名单隔离公开页面，撤回后使缓存失效。复验 G23 注销与实际组织交接，禁止把租户 ID 当授权；交付给 G25、G27、G28 的授权矩阵和数据样例。不改前端、依赖文件、公共端口与已冻结迁移。
写入范围遵守卡片，internal/iam/tenant、internal/iam/policy、internal/console/projects、test/phase2/g24。本卡报告为 reports/G24.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V67–V69，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R24　G24 独立只读 Review

~~~text
你是 G24 的独立审查人。开发会话已停写。请进入与开发者相同的 G24 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G24.md、reports/G24.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G24。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V67 切换组织后复用同一连接与旧项目 ID → 详情、列表及导出无泄漏
V68 并发移除两位最终所有者 → 至少保留一位合法所有者
V69 项目开发者申请授予组织财务角色 → 拒绝并留下脱敏记录
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
go test -v -count=1 -race ./test/phase2/g24/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H24　G24 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G24 当前补丁准予本地集成的情况。我授权仅对这一版 G24 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g24 仅含 G24 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G24 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G24 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## D26　G26　独立门户、登录和个人中心

~~~text
你负责 G26《独立门户、登录和个人中心》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G26 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g26；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G26.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G23，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G26 --done G21,G22,G23
和 G24 并行。负责门户、账户体验及共享 Web 工程。登录和资料接 G23。项目展示先以 G22 合同夹具开发，待 G24 汇入后验证公开与撤回，不能把夹具通过写成后端联通。为 G27、G28、G31 提前建立独立的前端模块注册机制、导航扩展点、API 客户端、测试入口与依赖锁。空目录也须能编译，禁止预引用尚不存在的模块。模型价格细节留给 G28。
写入范围遵守卡片，web/portal、web/console/src/account、web/console/src/shell、web/ui、web/package.json、web/package-lock.json、web/tsconfig.json、web/console/package.json、web/console/index.html、web/console/src/main.tsx、test/phase2/g26。本卡报告为 reports/G26.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V73–V75，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R26　G26 独立只读 Review

~~~text
你是 G26 的独立审查人。开发会话已停写。请进入与开发者相同的 G26 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G26.md、reports/G26.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G26。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V73 登录后退回公共页面 → 敏感内容不进入共享缓存
V74 会话过期时提交敏感变更 → 重新验证后显式确认，无静默重复提交
V75 窄屏与键盘独立操作 → 可完成注册登录和资料修改，错误提示可聚焦
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
npm --prefix web run build
npm --prefix web run e2e -- g26
go test -v -count=1 -race ./test/phase2/g26/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H26　G26 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G26 当前补丁准予本地集成的情况。我授权仅对这一版 G26 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g26 仅含 G26 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G26 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G26 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## W5　S00 准备第 5 批工作树

~~~text
S00，请在仓库根核实当前 phase2/integration 和 git worktree list，确认已集成并获负责人确认的完整前置至少包含 G21、G22、G23、G24、G26。以实际提交和审查记录为准。仅当这些条件满足时，授权你从最新共同集成提交建立第 5 批的独立本地工作树，不推送、不修改源码、不执行 accept。
python3 docs/phase2/cards/plan.py status --done G21,G22,G23,G24,G26
先记录集成 HEAD，检查没有未集成的关键变更，创建仓库同级 lai-p2-worktrees 父目录。下列命令只适用于不存在的分支和空闲路径。已有工作树必须核对归属及前置版本，不能强制重建。
git worktree add -b p2/g25 "../lai-p2-worktrees/G25" phase2/integration
git worktree add -b p2/g28 "../lai-p2-worktrees/G28" phase2/integration
逐个确认绝对路径、分支、HEAD 和 docs/phase2/cards/ 文件可读。分配隔离的本地 PG16 实例或 schema、临时目录、端口、测试账号和前端缓存。测试库名受一期脚本约束时，用不同 PG 实例下的独立 gateway_ledger_test，禁止清理共享库。只返回启动目录、基线和本批安排，不自动派生开发会话。
~~~

## D25　G25　项目密钥与即时撤销

~~~text
你负责 G25《项目密钥与即时撤销》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G25 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g25；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G25.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G24，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G25 --done G21,G22,G23,G24
只写项目密钥后端。绑定稳定主体、版本、密钥族、限额与允许范围，轮换后不得扩大账户上限或改变逻辑幂等域。覆盖排队期间吊销、失效通知丢失、旧版本、同主体重放。密钥明文仅首次出现，严禁日志、报告、浏览器存储和幂等回包再次展示。按 G22 确认的撤销时效验证。向 G27、G30 输出错误码、查询范围与发前复核约定，不提前改 engine 或客户账。
写入范围遵守卡片，internal/iam/apikey、internal/auth/projectkey、internal/console/keys、test/phase2/g25。本卡报告为 reports/G25.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V70–V72，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R25　G25 独立只读 Review

~~~text
你是 G25 的独立审查人。开发会话已停写。请进入与开发者相同的 G25 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G25.md、reports/G25.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G25。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V70 创建接口超时重放及导出列表 → 不再次返回明文，日志与追踪无密钥
V71 节点丢失撤销事件 → 超过撤销 SLO 不再授权，过期快照安全拒绝
V72 轮换后同主体重放同一业务键 → 不重新出站且旧 Key 到期失效
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
go test -v -count=1 -race ./test/phase2/g25/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H25　G25 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G25 当前补丁准予本地集成的情况。我授权仅对这一版 G25 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g25 仅含 G25 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G25 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G25 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## D28　G28　商品目录、价目版本与单次报价

~~~text
你负责 G28《商品目录、价目版本与单次报价》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G28 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g28；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G28.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G24、G26，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G28 --done G21,G22,G23,G24,G26
与 G25 可以并行。本卡依赖 G24 和 G26，无需等 G25。使用 G22 的身份约定及已有主体验证报价。试算不得出站、冻结或发权益。单测每百万输入20元输出60元，1000输入且500最大输出时上界50000000 CNY nanos，实际200输出时32000000。验证版本过期、调价、溢出和未知费用。若 Key 对接尚未合并，明示替身范围，集成后补验。不得改 G26 的锁文件及 G27 的页面。
写入范围遵守卡片，internal/catalog、internal/retail/pricing、web/portal/src/catalog、web/console/src/estimate、test/phase2/g28。本卡报告为 reports/G28.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V79–V81，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R28　G28 独立只读 Review

~~~text
你是 G28 的独立审查人。开发会话已停写。请进入与开发者相同的 G28 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G28.md、reports/G28.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G28。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V79 每百万输入20元输出60元，1000入200出 → 不含其他费时 32000000 CNY nanos
V80 报价到期或新价生效 → 不得悄悄提高已承诺的价格上限
V81 未知计价维度、超大 Token 和负数 → 拒绝无上界请求，运算不溢出
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
npm --prefix web run e2e -- g28
go test -v -count=1 -race ./test/phase2/g28/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H28　G28 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G28 当前补丁准予本地集成的情况。我授权仅对这一版 G28 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g28 仅含 G28 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G28 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G28 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## W6　S00 准备第 6 批工作树

~~~text
S00，请在仓库根核实当前 phase2/integration 和 git worktree list，确认已集成并获负责人确认的完整前置至少包含 G21、G22、G23、G24、G25、G26、G28。以实际提交和审查记录为准。仅当这些条件满足时，授权你从最新共同集成提交建立第 6 批的独立本地工作树，不推送、不修改源码、不执行 accept。
python3 docs/phase2/cards/plan.py status --done G21,G22,G23,G24,G25,G26,G28
先记录集成 HEAD，检查没有未集成的关键变更，创建仓库同级 lai-p2-worktrees 父目录。下列命令只适用于不存在的分支和空闲路径。已有工作树必须核对归属及前置版本，不能强制重建。
git worktree add -b p2/g27 "../lai-p2-worktrees/G27" phase2/integration
git worktree add -b p2/g29 "../lai-p2-worktrees/G29" phase2/integration
逐个确认绝对路径、分支、HEAD 和 docs/phase2/cards/ 文件可读。分配隔离的本地 PG16 实例或 schema、临时目录、端口、测试账号和前端缓存。测试库名受一期脚本约束时，用不同 PG 实例下的独立 gateway_ledger_test，禁止清理共享库。只返回启动目录、基线和本批安排，不自动派生开发会话。
~~~

## D27　G27　项目独立工作台、成员及 Key 管理

~~~text
你负责 G27《项目独立工作台、成员及 Key 管理》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G27 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g27；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G27.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G25、G26，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G27 --done G21,G22,G23,G24,G25,G26
和 G29 并行。依赖 G25 与 G26，使用 G24/G25 已实现的接口完成私有项目深链接、成员、权限、公开发布和 Key 全生命周期。验证切换租户时旧请求乱序返回、越权深链接、角色收回、吊销和复制失败。未接入的计费只显示待开通，禁止伪造真实余额。不要写 G28 的目录和报价、G29 的账务或共享前端入口，使用 G26 已留扩展点。
写入范围遵守卡片，web/console/src/projects、web/console/src/keys、web/console/src/members、test/phase2/g27。本卡报告为 reports/G27.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V76–V78，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R27　G27 独立只读 Review

~~~text
你是 G27 的独立审查人。开发会话已停写。请进入与开发者相同的 G27 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G27.md、reports/G27.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G27。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V76 项目 A 请求延迟返回后已切换 B → 页面与导出无 A 数据
V77 财务用户直接访问密钥操作页 → 无可执行入口且服务端拒绝写入
V78 复制失败后刷新创建页 → 无明文残留，可在确认后轮换
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
npm --prefix web run e2e -- g27
go test -v -count=1 -race ./test/phase2/g27/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H27　G27 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G27 当前补丁准予本地集成的情况。我授权仅对这一版 G27 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g27 仅含 G27 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G27 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G27 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## D29　G29　客户账、权益批次及并发预占

~~~text
你负责 G29《客户账、权益批次及并发预占》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G29 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g29；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G29.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G28，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G29 --done G21,G22,G23,G24,G26,G28
和 G27 并行。仅按 G28 的价目版本及 G22 的事务端口开发，不能反向依赖 G25 私有包。区分客户 CNY 纳元和一期 USD 成本。分开付费、赠送、调用冻结、退款冻结、信用额度与已消费，锁序稳定、凭证追加、可在调用方 PG 事务内参与预占，不允许暗中开启另一个独立提交。验证12元余额两次并发8元只有一笔成功、跨期未决、重复结算和异序修订。不改一期 engine/store。
写入范围遵守卡片，internal/retail/ledger、internal/retail/entitlement、internal/retail/archive、test/phase2/g29。本卡报告为 reports/G29.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V82–V84，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R29　G29 独立只读 Review

~~~text
你是 G29 的独立审查人。开发会话已停写。请进入与开发者相同的 G29 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G29.md、reports/G29.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G29。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V82 余额12元同时两次预占8元 → 仅一次成功，余额与所有分录一致
V83 赠金到期时仍有待核费用 → 保留原批次归属，不能形成可提现余额
V84 重复结算和乱序冲正 → 同版本去重，差额可重算，跨币种不抵消
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
go test -v -count=1 -race ./test/phase2/g29/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H29　G29 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G29 当前补丁准予本地集成的情况。我授权仅对这一版 G29 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g29 仅含 G29 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G29 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G29 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## W7　S00 准备第 7 批工作树

~~~text
S00，请在仓库根核实当前 phase2/integration 和 git worktree list，确认已集成并获负责人确认的完整前置至少包含 G21、G22、G23、G24、G25、G26、G28、G29。以实际提交和审查记录为准。仅当这些条件满足时，授权你从最新共同集成提交建立第 7 批的独立本地工作树，不推送、不修改源码、不执行 accept。
python3 docs/phase2/cards/plan.py status --done G21,G22,G23,G24,G25,G26,G28,G29
先记录集成 HEAD，检查没有未集成的关键变更，创建仓库同级 lai-p2-worktrees 父目录。下列命令只适用于不存在的分支和空闲路径。已有工作树必须核对归属及前置版本，不能强制重建。
git worktree add -b p2/g30 "../lai-p2-worktrees/G30" phase2/integration
逐个确认绝对路径、分支、HEAD 和 docs/phase2/cards/ 文件可读。分配隔离的本地 PG16 实例或 schema、临时目录、端口、测试账号和前端缓存。测试库名受一期脚本约束时，用不同 PG 实例下的独立 gateway_ledger_test，禁止清理共享库。只返回启动目录、基线和本批安排，不自动派生开发会话。
~~~

## D30　G30　接入客户账与供应商成本账

~~~text
你负责 G30《接入客户账与供应商成本账》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G30 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g30；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G30.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G25、G29，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G30 --done G21,G22,G23,G24,G25,G26,G28,G29
本卡直接依赖 G25、G29。G27 未完成时也可在已集成 G25/G29 的完整基线上启动。只在隔离 PG16 和本地模拟上游运行。按 request 一次冻结客户 CNY，按 attempt 独立预占供应商 USD，首发在同一 PG 事务，发前重验授权。保留唯一发送和旧回执保护。验证旧 FAILED/CANCELLED 晚到、切换、取消、费用未明、失败回滚、提交回执丢失、补证与账单修订。必须独立比对回环接收日志、客户凭证和每次成本；四组内部对账为空不能代替该证据。不对历史请求补扣客户费用。
写入范围遵守卡片，internal/engine、internal/store、internal/recovery、internal/app/phase2/billing.go、internal/retail/bridge、test/phase2/g30。本卡报告为 reports/G30.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V85–V87，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R30　G30 独立只读 Review

~~~text
你是 G30 的独立审查人。开发会话已停写。请进入与开发者相同的 G30 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G30.md、reports/G30.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G30。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V85 首个尝试确证未发，第二次成功 → 两次尝试各自有凭证，客户账只收一次
V86 旧失败回执晚到且供应商实际返回结果 → 不误解冻，正常结算与修订仍能完成
V87 客户预占已写时上游预算失败或提交不明 → 回滚或查主库恢复，禁止猜测后发包
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
make test-ledger
make test-recovery
go test -v -count=1 -race ./test/phase2/g30/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H30　G30 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G30 当前补丁准予本地集成的情况。我授权仅对这一版 G30 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g30 仅含 G30 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G30 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G30 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## W8　S00 准备第 8 批工作树

~~~text
S00，请在仓库根核实当前 phase2/integration 和 git worktree list，确认已集成并获负责人确认的完整前置至少包含 G21、G22、G23、G24、G25、G26、G27、G28、G29、G30。以实际提交和审查记录为准。仅当这些条件满足时，授权你从最新共同集成提交建立第 8 批的独立本地工作树，不推送、不修改源码、不执行 accept。
python3 docs/phase2/cards/plan.py status --done G21,G22,G23,G24,G25,G26,G27,G28,G29,G30
先记录集成 HEAD，检查没有未集成的关键变更，创建仓库同级 lai-p2-worktrees 父目录。下列命令只适用于不存在的分支和空闲路径。已有工作树必须核对归属及前置版本，不能强制重建。
git worktree add -b p2/g31 "../lai-p2-worktrees/G31" phase2/integration
逐个确认绝对路径、分支、HEAD 和 docs/phase2/cards/ 文件可读。分配隔离的本地 PG16 实例或 schema、临时目录、端口、测试账号和前端缓存。测试库名受一期脚本约束时，用不同 PG 实例下的独立 gateway_ledger_test，禁止清理共享库。只返回启动目录、基线和本批安排，不自动派生开发会话。
~~~

## D31　G31　开放文档与在线调试台

~~~text
你负责 G31《开放文档与在线调试台》。请实际编写代码、测试和报告，按任务卡执行，不只输出建议。
在我指定的 G31 工作树根目录工作。先核对 git rev-parse --show-toplevel、git branch --show-current、git rev-parse HEAD 和 git status --short --untracked-files=all，并读 AGENTS.md 与当前目录指令。并行模式预期分支 p2/g31；若我明确选择单树串行，使用指定的当前工作树。保留其他人的修改。
本次明确以 docs/phase2/cards/G31.md 为二期任务卡，读取 docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv 和相关草案。若有已批准的根 contracts/phase2/，以其为准。直接前置为 G27、G30，请核对这些前置已经集成且负责人确认，并读取其报告。
依次执行下列命令。--done 仅描述已确认的最小前置闭包，缺证不得依靠该参数宣称通过。
python3 tools/plan.py check
python3 tools/plan.py status
python3 docs/phase2/cards/plan.py check
python3 docs/phase2/cards/plan.py prompt G31 --done G21,G22,G23,G24,G25,G26,G27,G28,G29,G30
确认 G27 与 G30 均已集成。用 G26 预留入口连接 G27 项目、G25 密钥、G28 报价和 G30 双账。实现开发者文档、参数校验、在线调试、示例代码、请求查询与错误指引。只允许调用本站隔离入口。调试页支持短授权和用户临时输入的测试 Key，示例、URL、存储、日志与追踪无秘密。提交前展示环境和预计最高额，提交后展示请求号、用量、实扣与待核状态。演示同键弱网重放及组织切换；G32 之后的 SDK/CLI/MCP/WS 仅注明规划中。
写入范围遵守卡片，web/developers、internal/console/playground、docs/public、test/phase2/g31。本卡报告为 reports/G31.md，有历史则保留并写新修订。先提供可复现失败断言，再做最小实现。如依赖共享接口、DDL 或锁文件超出授权，列出精确契约差异交 S00 处理，继续独立工作，不擅自跨卡。模型仅用隔离回环，数据库、测试端口和缓存按工作树隔离，不接生产或真实支付，不做容量和长稳验证。
按原卡逐项复验 V88–V90，实际运行全部卡内命令和必要回归。报告列出修改和未跟踪文件、测试名、退出码、跳过项、风险、回退与待集成项。git diff --check 和 git status --short 收尾。输出 READY_FOR_REVIEW、BLOCK 或 NEED_EVIDENCE。禁止提交、合并、推送、执行 accept、改 progress、启动别的任务或派生 Codex。
~~~

## R31　G31 独立只读 Review

~~~text
你是 G31 的独立审查人。开发会话已停写。请进入与开发者相同的 G31 工作树，核对绝对路径、分支、git rev-parse HEAD、git status --short --untracked-files=all、git diff 和 git diff --cached。必须打开未跟踪的实现、测试和报告。不要只看 HEAD 或未含补丁的另一份检出。
读 AGENTS.md、docs/phase2/cards/G31.md、reports/G31.md 最新版本、相关契约，运行 python3 docs/phase2/cards/plan.py review G31。按下列要求独立复测，禁止修改源码、报告或验收状态，需生成临时文件时用保留当前差异的隔离副本。禁止提交、推送、真实出站、付款或容量验证。
V88 刷新、复制示例、错误上报 → 不携带真实 Key 或请求正文
V89 连续点击或弱网导致重放 → 同一逻辑操作只记一次费用
V90 从文档切换组织再运行 → 清空旧凭证，服务端复核身份与报价
核对写入边界、前置、并发、权限、商业记账与一期兼容性。要求实际测试断言，不允许把模拟接口当产品联通。按卡运行
npm --prefix web run e2e -- g31
go test -v -count=1 -race ./test/phase2/g31/...
输出审查版本、逐项证据、失败复现命令、文件位置、风险等级和 PASS / BLOCK / NEED_EVIDENCE。若涉及 G22，区分契约提案复核和实现复核，前者只判断提案能否进入实施，不能当本卡验收。
~~~

## H31　G31 负责人确认后本地集成

~~~text
S00，本条只适用于我已检查开发报告和独立 Review、确认 G31 当前补丁准予本地集成的情况。我授权仅对这一版 G31 执行以下本地操作，不推送、不合并 main、不执行 accept、不改一期 progress。
核对独立审查结论与相同工作树的 HEAD、差异、未跟踪文件和报告。若审查证据不在本会话，请使用我附的审查结论；缺失、变更漂移、有阻塞或缺必测证据先停在集成前。禁止猜测本人验收。
确认 p2/g31 仅含 G31 范围与本卡报告，逐文件检查并暂存，检查 git diff --cached --check 与暂存清单。禁止 git add . 或纳入秘密、依赖目录、临时产物。只对批准的文件创建本地提交；若同版提交已存在则核对后复用。回到干净的 phase2/integration，核验分叉基线和其他已集成卡，再逐个分支本地合并。冲突、测试失败时标记阻塞，禁止强制覆盖、丢弃其他工作或开放依赖卡。
在整合后的实际版本运行两套计划 check、G31 规定验证以及受影响前置的回归。读到代码已经提交但回归没过，不声明 done。成功后列出 G31 的来源提交、集成 HEAD、本次复验结果、负责人确认来源、累计确认集合与现已解锁的卡。清单保留在会话里，不替我修改验收状态；不要删除工作树。
~~~

## FIX　按 Review 结果定向修复

~~~text
回到刚才的开发任务，只处理我在下方附上的本卡独立 Review 发现。按照 docs/phase2/cards/ 下对应卡片的写入范围，逐项复现、补测试、修复并回归，保留不成立项的实证与原始编号。不得扩展到别的卡，不改共享契约或旧验收记录，不提交推送，不接真实模型或支付，不做容量测试。输出每一项修复前后的测试断言、最新文件清单、未解决问题与更新后的报告。修复后由独立会话复核。若缺少 Review 内容，先定位可见的本卡 Review，无法取得就指出缺失，禁止自行杜撰。

请在同一条消息末尾附上实际 Review 结果。
~~~

## F31　G21–G31 联合验收

~~~text
你负责 G21–G31 独立联合验收。进入 phase2/integration 对应的完整集成工作树，读取 AGENTS.md、docs/phase2/project-plan.md、docs/phase2/cards/acceptance.csv、G21–G31 正文、每份 reports/Gxx.md 和实际提交。只读复核，仅可新增 reports/G21-G31-regression.md；禁止修改工程或用例，禁止提交、推送、accept 或启动 G32。
核实 G21–G31 修改都包含在同一 HEAD，记录未跟踪内容、版本和基线差异。运行两套计划 check；逐项复验 V58–V90，合计33项，逐项报告证据和跳过原因。仅使用隔离 PG16 和回环模型，不接真实供应商、真实支付，不验证容量或长稳。按本地实际运行卡内命令、make check、make test-ledger、make test-recovery、make e2e-h2、npm --prefix web run build 及 G26、G27、G28、G31 浏览器测试。若目标未就绪，记录真实缺口，不得用空测试代替。
贯通账号注册、创建租户/项目、授权成员、创建并轮换 Key、选择模型、试算、在线调用、查询费用和请求。复核项目公开撤回、跨租户读取、回调重放、旧授权复用、调试页面秘密泄漏、请求重放、未决释放、串行切换、错误提交、旧请求兼容。用1000输入、上限500、实际输出200的合同样例核对客户预占0.050元、实扣0.032元、余量0.018元，核对每个 attempt 成本凭证和独立模拟接收记录。客户应收不会被供应商乱序补差直接改写。
按模块给出 PASS、BLOCK、NEED_EVIDENCE。资金错误、越权、重复出站、泄密、必测缺证均不建议通过，列出返工卡及最小复测列表。结论仅覆盖本批功能，不涉及上线，不覆盖后续卡。
~~~
