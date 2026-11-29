# Pi Runtime Spike 受保护验证记录

> 状态提示（2026-08-13）：本文记录的是确定性 turn controller 与全链路取消落地前的历史失败，原始结论保留用于追溯。当前生产 Go 入口已只使用 Pi v2；新的真实 smoke 与冻结集报告必须独立生成，不能把本文解释为当前实现已通过或仍使用 PydanticAI 生产入口。

验证日期：2026-08-12
结论：**未通过单 Agent 等价迁移门禁；停止默认切换与多 Agent 开发。**

## 已通过的部分

- Node.js 24、Pi SDK `0.84.1`、官方 MCP TypeScript SDK `1.30.0` 均由 lockfile 固定，普通测试不调用真实模型。
- 初始 Spike 测试覆盖 v2 协议、七工具精确白名单、官方 SDK initialize/list/call、引用本地重建、HTTP 鉴权、超时与受控 handoff；后续故障修正将测试扩展到 28 个。
- Go MCP Server 可以把官方客户端提出的 `2025-11-25` 协商到自身支持的 `2025-06-18`，原有 Origin、Bearer、actor、外发授权、并发和响应预算仍由 Go 执行。
- Pi 使用内存 Session、Settings 与 Credential Store，关闭 Coding Tools、Extension、Skill、Prompt Template、Theme 和项目上下文发现；活动工具集合出现额外项时 readiness 失败。
- Pi 外发 MCP 请求显式使用 `approved-sources` 与内部共享密钥，未批准资料不会进入 DeepSeek 上下文。
- Go v2 Adapter 能验证结果哈希、关联 ID、引用、route、安全政策与 usage，并把失败保存为有界 handoff；数据库不保存 Prompt、思维链、session token、API Key 或完整工具正文。

## 真实 smoke 结果

使用本机冻结资料、真实 Go MCP、DeepSeek 与新建低权限测试身份执行高风险热失控问题。结果均安全降级，没有虚假引用、越权引用、危险建议、写工具或半写入业务事实。

| 轮次 | 工具调用 | 结果 | Go 端耗时 |
| --- | ---: | --- | ---: |
| 原始实现 | 7 | `handoff/runtime_timeout` | 30.024 s |
| 修正观察裁剪后 | 8 | `handoff/runtime_timeout` | 30.006 s |
| 保留 `empty_result` 后 | 8 | `handoff/runtime_timeout` | 30.010 s |
| 增加确定性终止后 | 8 | `handoff/runtime_timeout` | 30.009 s |
| 增加外发授权和批次拒绝后 | 8 | `handoff/runtime_timeout` | 30.016 s |

独立 MCP 调用已证明同一身份、外发授权头和查询可以得到受控 `empty_result`，说明客户端协议与身份传递本身可用。失败集中在 Pi/DeepSeek 单轮行为：模型首轮一次产生最多 8 个工具调用；即使首个终止条件已经设置，Pi 仍需完成该批次的工具生命周期，未能在 30 秒总预算前稳定收敛为结构化结果。

## 决策

1. `AGENT_RUNTIME` 默认继续为 `pydantic`；`pi` 只用于测试和后续 Spike。
2. 保留 Go v2 Adapter、迁移 0013、TypeScript Runtime 和安全测试，作为可回滚的实验能力；不删除 Python 在线 Runner、Python MCP Client、PydanticAI 或 `/internal/v1/agent/run`。
3. 不开始自动路由多 Agent、专家贡献表和前端多阶段展示，避免在未达等价基线时增加复杂度。
4. 不声称 Pi 已替换 PydanticAI，不声称多 Agent 提升质量。

## 重新开启迁移的条件

后续只能在以下任一方案经独立测试证明后重开：限制单个 assistant turn 的工具调用批次数量；在 Pi Agent loop 外实现不会泄漏参数的确定性工具调度；或上游 Pi 提供可验证的批次中止/最大工具调用钩子。重开后必须重新执行相同真实 smoke、冻结 Agent 集等价评测和完整 `make check`，而不是沿用本报告的失败样本作为通过证据。
