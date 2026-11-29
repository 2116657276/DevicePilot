# DeviceCopilot

DeviceCopilot 是一个本机优先、可审计的开放桌面 3D 打印设备诊断 Agent 项目。它的重点不是扩大模型权限，而是把版本化资料、型号/固件范围、只读检索、证据引用、人工接管和工单确认放进 Go 控制面的确定性门禁中。

当前在线链路是：`Go capability/evidence gate → TypeScript Pi 单 Agent → Go Knowledge MCP → Go validation`。Go 负责鉴权、业务规则、事务、审计和全部业务写入；Pi 只能调用七个只读 `knowledge.read.v1` 工具；Python 只做 Docling、BGE-M3 和离线评测。`needs_clarification` 与 `boundary` 直接由 Go 返回，不调用 Pi。完整边界见 [架构](docs/architecture.md) 与 [Agent 设计](docs/agent-design.md)。

## 项目要解决什么

普通 RAG 可以检索后回答；设备诊断还必须先确认设备、固件、意图和证据适用范围，并在资料不足时停下。这个项目用“已发布能力切片 + evidence packet”约束模型：模型只能在 Go 授权的引用范围内组织说明，Go 会再次复核 citation、revision、chunk、内容哈希、设备适用范围和安全规则。

```mermaid
flowchart LR
    U["Web 工作台"] --> G["Go 业务控制面"]
    G --> C["Capability / evidence gate"]
    C -->|supported| PI["Pi single Agent"]
    C -->|clarification / boundary| H["Go 结构化追问或人工接管"]
    PI --> MCP["Go Knowledge MCP\nknowledge.read.v1"]
    MCP --> G
    PI --> M["受保护 Provider / 本地 Fixture"]
    G --> DB["PostgreSQL + pgvector"]
    G --> O["MinIO"]
    W["River Worker"] --> PY["Python Docling / BGE-M3"]
```

## 当前可证明的能力

- R10 v4 的承诺域固定为 3 条 `supported` capability；47 条 `coverage_gap` 保持为显式 handoff 边界，不能以宽泛关键词绕过。
- 同一诊断 session 保存有限的已确认事实和待补字段；补答改变结构化能力决策，而不是把完整对话或思维过程喂回模型。
- `evidence-packet.v1` 将 capability、source、revision、chunk、hash、knowledge layer 和适用范围绑定到允许的引用；不匹配或证据不足时安全接管。
- published release 绑定 manifest、冻结 case set、来源/审核/Embedding 快照、runtime、模型/Prompt 标识和工具注册表；启动与发布评测会失败关闭。
- `portfolio-quality.v1` 用 8 条冻结旅程记录质量、控制面性能、工具数、Token 与估算成本；用户可提交三态结果反馈，管理员只读取脱敏聚合。

这些内容不代表完整 3D 打印机覆盖、真实模型准确率、真实维修成功率、厂商认证或生产 SLA。最新 Fixture 快照及其复现边界见 [R13 质量证据](docs/evaluations/r13-portfolio-quality-fixture-2026-08-21.md)。

## 本机运行

```bash
cp .env.example .env
cd services/ai && uv sync --locked && cd ../..
cd services/agent-runtime && npm ci && cd ../..
make prepare-model
make install-govulncheck
make up
```

普通 `make up` 不触发资料发现或模型外发。常用验证命令：

```bash
make check
make portfolio-quality
make release-scan
AGENT_PROVIDER=fixture make pi-local-eval
```

项目声明 Node 26，`govulncheck` 固定为 `v1.7.0` 并安装到被 Git 忽略的 `bin/`。真实质量抽样只能通过显式的 `make portfolio-quality-real` 进入；外发治理、凭据或环境不满足时必须如实报告 `not_run`。

## 当前开发方向

后端的能力、证据、发布和反馈闭环已完成。下一轮优先让前端的“设备选择 → 诊断 → 补答 → 证据/下一步 → 反馈”体验更顺畅，并补少量可复现的浏览器与契约测试；知识扩展和 Team 路由都必须满足独立的触发条件。完整顺序、进入条件和退出条件见 [当前开发计划](docs/development-plan.md)。

## 安全与非目标

项目不执行真实打印机控制、G-code、固件刷写或自动维修。Pi 不访问 Shell、文件系统、SQL、任意 URL、Redis、MinIO 或业务写接口；不保存思维链、完整 Prompt、完整工具正文、API Key 或用户会话 token。原始资料、模型缓存、`.env`、MinIO 数据和完整模型响应不进入 Git。

建议阅读顺序：

1. [当前开发计划](docs/development-plan.md)
2. [系统架构](docs/architecture.md)
3. [评测规范](docs/evaluation.md)
4. [资料来源与许可](docs/data-sources.md)
5. [本机运行手册](docs/runbook.md)

仓库自有代码使用 Apache-2.0；第三方资料、模型和库遵循各自许可证或使用条款。
