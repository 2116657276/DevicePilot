# DeviceCopilot

DeviceCopilot 是面向开放桌面 3D 打印设备的可审计售后诊断与工单协作项目。它把版本化资料、PostgreSQL/pgvector 混合检索、只读 Agent、引用校验、人工接管和工单确认串成一条本机可复现链路。

项目验证的是资料追溯、型号/固件隔离和安全降级边界，不执行真实打印机串口控制、G-code、固件刷写或自动维修动作，也不宣称覆盖所有打印机或具备厂商认证维修能力。

## 当前状态（2026-08-12）

- 最新 R10 v4：[`20260809T160518Z`](eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json) 为 3 条 supported、47 条 coverage gap；supported Recall@10=1，coverage-gap failure 和负向门禁失败均为 0，引用 4/4 可访问，状态为 `quality_passed_coverage_limited`。其中 13 条首轮高风险项都有可审计 blocker，R10 不能标记为完整覆盖。
- R10 v1 的 32 个 revision、564 个 chunk/embedding 是冻结分母；v2/v3（含 v3 的 18/32）均为独立历史快照，不能与 v4 计数相加或互相替代。v4 重新按当前来源快照判定，15 条 v3 supported 在 v4 变为 coverage gap；这反映评测口径更严格、资料覆盖仍不足，不是可宣称的质量提升。Sovol 和 RRF 不计入 R10 分母。
- 严格 DeepSeek：最新 4 条固定质量场景 4/4 通过，`safe_degraded_count=0`，报告为 [`20260809T103558Z-real-quality`](eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json)。它只在显式质量命令中运行。
- Sovol PDF 已独立解析验收；RRF 三份资料作为 `reprap_firmware` 生态层独立 active，不绑定品牌/型号。
- 本次审计读取到的本机库为 37 个 active revision、630 个 chunk/embedding，应用迁移版本为 12；这是本地演示规模，不代表服务覆盖率或生产 SLA。
- 本轮 Portfolio 工程改进已完成主要代码批次：Go 默认本机绑定、注册/诊断资源控制、MCP batch 预算、一次性 token 脱敏持久化，以及前端诊断—工单—协作闭环、错误重试、角色状态操作、会话失效处理、工作人员客服队列和路由懒加载均已通过本机门禁。最终评审与剩余风险见 [`docs/engineering-review-2026-08-12.md`](docs/engineering-review-2026-08-12.md)。
- 后续本机加固已补齐 API 安全响应头、MCP actor 并发与 768 KiB 累计响应上限，并通过 React vendor 分包把入口 chunk 从约 803 KiB 降至约 544 KiB；Vite 的大 chunk warning、跨实例共享限流、高并发/运营级客服队列、工单 WebSocket、附件/图片扫描和开发依赖审计仍如实保留为后续风险。

## 立即运行

面向使用者的完整说明在 [`docs/user-guide.md`](docs/user-guide.md)：

```bash
cp .env.example .env
cd services/ai && uv sync --locked
cd ../..
make prepare-model
make up
```

常用命令：

```bash
make status    # 查看状态
make restart   # 重启本机服务
make down      # 关闭本项目启动的进程
make check     # 快速代码、测试和前端检查，不调用 DeepSeek
make deepseek-quality  # 同步固定来源许可并运行真实严格质量评测
```

`make check` 会运行 Go 普通测试与 race、Python pytest/Ruff、前端 strict typecheck/Vitest/build、OpenAPI/迁移/数据集门禁；前端没有额外引入 ESLint/Prettier，避免为小型本机 Portfolio 增加无必要依赖；`govulncheck` 未安装时会明确显示 skipped。浏览器 mock 回归可单独运行 `make web-e2e-mock`。当前本机验证不执行 Docker、Docker Compose 或 OrbStack；容器验证必须先获得明确授权。

默认网页地址是 <http://127.0.0.1:18100>。登录用户使用诊断工作台；客服、工程师和管理员可以进入 `/work-orders` 浏览最小客服队列并处理工单，管理员还可以进入 `/operations` 查看脱敏质量快照和资料治理状态。

## 关键边界

- Go 负责鉴权、权限、事务、状态机、审计和正式业务写入；Python 负责文档解析、Embedding 和 Agent 适配，不直接连接业务数据库。
- Agent 只能调用登记的只读 Knowledge 工具；工单必须由 Go 的确认接口创建。
- 普通 `make up` 保持外部 Agent 关闭。`make deepseek-quality` 只允许固定、已审核的 12 个 Klipper revision 外发最多 3 个证据片段；RRF、本地用户资料、内部案例和未批准来源始终不进入外部模型请求。
- PostgreSQL + pgvector 是唯一数据库和向量检索方案；不引入 MySQL、Qdrant、Redis、Docker 或新的公开业务接口。

## 文档

建议按职责阅读，而不是在多份文档中反复比对状态：

- 使用项目：[`docs/user-guide.md`](docs/user-guide.md)
- 架构和边界：[`docs/architecture.md`](docs/architecture.md)
- 本轮工程评审与改进计划：[`docs/engineering-review-2026-08-12.md`](docs/engineering-review-2026-08-12.md)、[`实施计划`](docs/superpowers/plans/2026-08-12-devicecopilot-portfolio-improvement.md)
- 当前阶段、待办与审计事实：[`docs/roadmap.md`](docs/roadmap.md)、[`docs/current-priorities.md`](docs/current-priorities.md)、[`docs/progress-audit.md`](docs/progress-audit.md)
- R10 覆盖运营与评测：[`docs/r10-v4-coverage-ops.md`](docs/r10-v4-coverage-ops.md)、[`docs/evaluation.md`](docs/evaluation.md)
- 资料来源与许可证：[`docs/data-sources.md`](docs/data-sources.md)、[`docs/provenance.md`](docs/provenance.md)
- 运维与完整验证：[`docs/runbook.md`](docs/runbook.md)
- 历史阶段和验收入口：[`docs/next-phase.md`](docs/next-phase.md)

开发和审阅仍须遵守 [`AGENTS.md`](AGENTS.md)。历史验收文档保留当时事实，不作为当前状态来源。

仓库自有代码使用 Apache-2.0；第三方资料、库、模型和原始文件遵循各自许可证或条款。`.env`、原始资料、MinIO 对象、模型缓存和完整模型响应不提交到仓库。
