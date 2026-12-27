# G17 纯测试启动清单

只在非特权、允许回环 TCP/UDP 的隔离开发机运行。没有发布动作。测试有意中断进程和连接，所有目标均由本次测试创建。只使用合成数据，不需要供应商账户、共享数据库或真实证书。

## 启动

从仓库根目录执行。准备 Go 1.26 以上、race 所需 C 工具链和已缓存的 go.mod 依赖，把同一套 PostgreSQL 16 的 bin 目录放在 PATH 首位。全仓回归还需要 createdb 和 Python 3。

```sh
python3 tools/plan.py check
python3 tools/plan.py status
make rehearse-local
```

- 确认 G16 已验收。单独的本地演练运行 [local.sh](local.sh)，每个集成用例自建私有集群。脚本用空环境启动 Go，只传 PATH、HOME 和固定的离线 Go 选项。无需设置 TEST_DATABASE_URL。跳过、缺项、无测试、无法启动 PG 或 UDP 都返回非零。
- V50 必须同时通过 H2 和 H3 两个 [TestV50BetweenPolls](../../test/rehearsal/recovery_test.go) 子用例。故障期间不发就绪探针，只让一个入口收到应用 503。恢复后两路新请求都应返回 503，原请求状态应可查询。再次停库后还应拒绝复用前次核验结果。
- [TestV50LedgerTimeout](../../test/rehearsal/recovery_test.go) 要求 PG 先超时和网关先超时两种情况分别通过 H2→H3、H3→H2。仅在本次私有库锁住 `gateway_requests`，用 PG 锁等待确认查询已阻塞。首次响应分别为 503 和 504。解除阻塞后先试另一协议，确认就绪后再试原协议。两路均使用新的合成操作，都应返回 503，原未决冻结额不变。
- V50 还必跑 [TestV50Committed 和 TestV50SettlementSignal](../../test/rehearsal/recovery_test.go)。H2→H3、H3→H2 分别在首段 SSE 后停库。旧流为 HTTP 200 且不完整，PG 重启前就应冻结。恢复后先试另一入口，两路均须拒绝。核清原尝试、账单和水位后才能解冻。每个夹具独占进程内的结构化事件监听，串行运行，中途替换监听器会使后续付费准入关闭。
- [TestV50Delivery 和 TestV50DeliveryPermit](../../test/rehearsal/delivery_test.go) 覆盖结算成功后交付记录写入失败。PG 锁等待超时、停库重启分别跑 H2→H3 和 H3→H2，四项均必跑。HTTP 200 仍可伴随交付记录未确认。确认原结算事件保持不变、未决冻结保留、双入口拒绝新付费操作，旧许可不能解冻。
- [TestV50WAL](../../test/rehearsal/recovery_test.go) 在原账款已核清后分别注入 `0/0`、`00000000/00000000` 和格式错误的 WAL 位点。三项均为必跑。H2、H3 都应返回 503，上游收件保持 1 次。换回故障前保存的有效位点并重新核验后才能解冻。
- 交接时可执行 `sh deploy/rehearsal/verify.sh`。它用另一个私有集群为仓库已有的 `make verify` 准备 gateway_ledger_test，成功后接着跑 `make rehearse-local`。前者的 TEST_DATABASE_URL 不进入后者。不要把现有数据库接入这两个脚本。
- 若本机没有 PG 或 UDP，仍可执行 `GOWORK=off GOPROXY=off go test -count=1 -v -run '^TestV51Veto$' ./test/rehearsal`。这只覆盖证据判定，V49、V50 和 V51 实库演练仍须单列为未跑。
- 记录脚本打印的私有日志路径、退出码、HEAD 和工作树差异。临时目录权限 0700，日志按 0600 创建。终端只展示演练统计。全仓详细日志仅供本地复核，分享前另做脱敏。保存汇总到验证记录，临时目录可能被系统清理。

## 环境与迁移顺序

| 顺序 | 启动项目 | 必查条件 |
|---|---|---|
| 1 | [PG16](../../test/rehearsal/cluster_test.go) | mktemp 私有目录，禁用 TCP，host 认证拒绝，只允许目录内 Unix socket。确认版本、可写主库及当前连接无网络地址。PGDATA 只来自本次创建的目录 |
| 2 | schema 与权限 | owner 新建 g17 和两个 NOLOGIN 角色。固定 search_path。依次应用 [001](../../migrations/001_ledger.sql)、[002](../../migrations/002_ledger_guards.sql)、[runtime](../../migrations/runtime.sql) 给两个角色。撤销 worker 的请求和尝试 INSERT，再应用 [queues](../../internal/store/recovery/queues.sql)。不重复执行 contracts/ledger.sql |
| 3 | 账户与凭据 | 租户、项目各 1,000,000 USD nanos，初始冻结和实扣为零。仅 Chat 和按授权查询，无任务管理。每次最多一次实际尝试。V51 只在私有项目模拟耗尽 |
| 4 | [回环夹具](../../test/rehearsal/fixture_test.go) | G03 种子 31、2 个事件、上限 8。固定 lab-a，价格 lab-1，第二部署为拒绝桩。检查 [test-only 策略](../../testdata/anthropic/policy.json) 的有效期，过期停止。PG 只在本次私有集群启动和停止 |
| 5 | 双入口与 SDK | TLS 仅信本次 httptest 测试证书。H2 和 LQUIC H3 共享同一 app.Server、身份、账本和测试准入。回环同址 TCP/UDP 动态端口，H3 最大活跃 16，禁用早期数据。默认只选 H2。V51 同端口 UDP 只收不响应 |
| 6 | 探针和 worker | TLS GET /livez、/readyz 返回 200，再启用测试桶。失败关闭相关准入。[worker](../../cmd/worker/main.go) 按用例启动，独立角色，使用直接 PG 会话。恢复检查和终止见[值班手册](../../docs/runbooks/G17.md) |

## 密钥引用

| 引用位置 | 来源与作用域 |
|---|---|
| app.Config.Keys、HMACKey | 两个测试租户独立随机令牌，网关仅持校验摘要。幂等摘要密钥每个用例随机生成，重启 PG、worker 时保持不变 |
| test/key-a、test/key-b | 对应 UpstreamKey 和 Messages.APIKey，由夹具进程内临时签发。两个地址都从本机新建监听器获取。策略中的 .invalid 地址不参与拨号 |
| CertFile、KeyFile | 测试证书和私钥写入独占临时文件，权限 0600。SDK 使用独立根池，校验主机和协议。仅供回环 |
| DatabaseURL、WORKER_DATABASE_URL | 根据本次私有 socket 构造，分别指定 gateway 和 worker 角色。worker 子进程只接收自己的连接参数 |

上述引用描述夹具接线。网关的私有 JSON 加载器不解析密钥管理器引用。外部环境需由受控启动器解析引用、挂载只读私有文件并隔离管理网。禁止把连接串、原始幂等键、密钥、请求或回复写入交接记录。

## 终止检查

停止发起请求，关闭新准入，按期限排空，再关闭 SDK、入口、应用和上游。检查服务返回、原 TCP/UDP 地址可重绑、额外 PG 会话和 advisory lock 为零。正常退出只移除本次临时数据。异常退出先保留私有日志，核对本次目录、owner、postmaster.pid 和 socket，再对该目录用 `pg_ctl -D "${RUN_DIR:?}/data" -m fast -w -t 20 stop` 的等价命令停库。不得依赖默认 PGDATA、全局进程名或通配符清理。
