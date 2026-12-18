## 14　实现依据与验证边界

本设计依据 2026-12-18 核阅的 LQUIC 固定提交和下列官方技术资料。仓库代码能力、建议方案与验收门槛分列。套件尚未实现网关，接口、表结构、策略及测试都是后续工程的可评审输入。

| 资料 | 设计采用的约束 |
|---|---|
| [LQUIC 模块声明](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/go.mod) 与 [取消测试](https://github.com/luzhuzai/LQUIC/blob/53a416180b3db247d83da84c0640bc0b479949fc/http3/streaming_test.go#L312-L365) | 直接嵌入 Go，验证取消单流后复用。供应商停费仍需独立证据 |
| [HTTP/3 RFC 9114](https://www.rfc-editor.org/rfc/rfc9114.html#section-3.1.1) 与 [QUIC TLS RFC 9001](https://www.rfc-editor.org/rfc/rfc9001.html#section-9.2) | 协议发现与 UDP 不可用回退，付费接口拒绝早期数据 |
| [Go net/http Transport](https://pkg.go.dev/net/http#Transport) | 检查复用连接重试、重定向、幂等头及可重放正文 |
| [OpenAI Chat](https://developers.openai.com/api/reference/resources/chat) | usage 流可能因中断而缺失，最终费用不得一律按零 |
| [Anthropic Messages](https://platform.claude.com/docs/en/api/messages/create) 与 [事件流](https://platform.claude.com/docs/en/build-with-claude/streaming) | 顶层 system、累计用量、ping 与错误事件 |
| [OpenAI 工具调用](https://developers.openai.com/api/docs/guides/function-calling) | 自定义函数由应用执行并回填结果，网关限定模型请求 |
| [PostgreSQL 16](https://www.postgresql.org/docs/16/explicit-locking.html) | 固定顺序的短事务、唯一约束与条件更新 |
| [Codex 项目指令](https://developers.openai.com/codex/guides/agents-md/)、[工作树](https://developers.openai.com/codex/app/worktrees/)、[非交互模式](https://developers.openai.com/codex/noninteractive/) | 仓库规则、隔离会话、从标准输入传入任务和只读审查 |
