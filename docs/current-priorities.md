# 当前工作优先级

完整阶段、进入/退出条件和验证命令见 [当前开发计划](development-plan.md)。本页记录最近完成的优先级批次与当前明确边界；P1 批次 C 的 v1 与批次 D 的最新 v2 都已通过候选门禁，v2 仍等待人工发布审批，P2 批次 A 与阶段 3 交付证据已完成，P3 公开部署目前只有研究提案，尚未授权实施。

## 已完成：P2 批次 A——诊断工作台可维护性与恢复体验

本批次不改变公开 API、数据库模型或 Go/Pi 的职责边界，继续使用 React、Ant Design、TanStack Query 和现有 OpenAPI 类型。`DiagnosticWorkspace` 已收敛为页面编排层，设备上下文、诊断输入、工单侧栏分别拆为独立组件；会话 hook 仍统一管理创建、发送、结果、草稿确认和 SSE/轮询降级。诊断请求失败时，界面会保留最近一次请求并提供显式“重试上一轮”入口，沿用原有幂等键语义，不把重复点击转化为新的业务事实。

本轮新增组件回归覆盖设备查询失败重试、P1 固件/主板能力标签、空输入禁用、follow-up/新会话/发送回调以及诊断请求失败后的重试闭环。已通过 Web 单元测试（19 个测试文件、58 条用例）、TypeScript 类型检查、ESLint、生产构建、包体积预算、三轮 Lighthouse、5 条 Mock E2E 和 9 条视觉回归；仓库级 `make check` 也已通过。

本批次的实现记录与收益/风险见 [P2 诊断工作台评估](evaluations/p2-diagnostic-workspace-2026-08-28.md)。阶段 3 的真实依赖回归与迁移兼容证据已补齐，记录见 [P2 集成交付证据](evaluations/p2-integration-evidence-2026-08-28.md)。

## 已完成：P2 阶段 3——真实依赖回归与交付证据

新增 `TestRealDiagnosticAttachmentPostgresMinIO`，仅在 `TEST_REAL_ATTACHMENTS=1` 且显式提供 PostgreSQL/MinIO 配置时运行。测试覆盖真实对象写入、PostgreSQL 元数据、River 事务入队、幂等重放及孤儿对象清理、附件处理就绪、下载、列表和越权 404；未设置该开关时本测试跳过，不会因为附件回归自动触碰开发者数据库。

新增 `make migration-compat` 与 `scripts/check-migration-compat.sh`，在明确指定的临时数据库上执行两次正向迁移，校验 Goose/River/附件/claim 表和 pgvector 扩展。常规 push/PR workflow 现在归档 `make check`、release scan、迁移和前端质量日志；手工触发的 [optional-real-integration workflow](../.github/workflows/real-integration.yml) 提供 PostgreSQL + MinIO 的可复核证据。

## P1 批次 C——Ender-3 S1 固件/主板兼容性核对（candidate v1，等待人工发布审批）

本批次基于已审核并已进入 active 索引的 `marlin-configurations-ender3-s1-readme`，新增一个只读的 `creality-ender3-s1-marlin-firmware-board-compatibility` 能力。它只允许回答固件升级前的主板/芯片版本核对和适用范围问题，不执行刷写、固件写入、G-code 或真实设备控制。

候选闭环文件为 `data/capabilities/diagnostic-capabilities-p1-v1.json`、`eval/capability/capability-release-p1-v1.json` 和 `data/capabilities/diagnostic-runtime-release-p1-v1.json`。证据绑定到来源 revision `2.1.2.7-commit-0f1288e5d270bc19d964515860300b3e260ed022`、chunk `dc347a13-5015-4abd-8b2c-5f8ba8ccee28`，chunk SHA-256 为 `95ede43110e0cade9ac1f9b44a82d4d71bec4518d4b73bda43e985ed5dbc4f67`。来源仍按 GPL-3.0-only、Creality Ender-3 S1、Marlin、exact_model 范围解释。

当前 candidate release 已通过 12 条状态/边界 case 的确定性门禁（status accuracy 1.0），同时保留 R10 v4 的 3 条 supported 与 57 条非支持样例检查。它尚未替换现有 `r10-v4-initial` published runtime；人工确认资料适用范围和发布声明后，才可生成新的 published release 并切换运行时。

技术复核结论与审批清单见 [P1 技术复核](evaluations/p1-capability-release-review-2026-08-28.md)。验证入口：`make p1-capability-eval` 或 `scripts/devicepilot.sh p1-capability-eval`。在真实审批人签署前，禁止把 candidate 改为 `published`。v1 仅作为历史可复现候选保留；当前建议审阅下方的 v2 完整候选包。

## P1 批次 D——Ender-3 S1 Klipper 配置参考范围（candidate v2，当前候选）

批次 D 基于已审核、已激活的 `klipper-creality-ender3-s1-config`，新增 `creality-ender3-s1-klipper-configuration-reference`。它仅用于确认固定上游示例配置在“Creality Ender-3 S1 + Klipper + exact_model”范围内是否可作为只读参数参考；不把示例配置包装为厂商服务手册，也不允许复制参数、变更配置、执行命令、刷写固件、G-code、真实设备控制或 MCU/连接故障排查。

候选闭环文件为 `data/capabilities/diagnostic-capabilities-p1-v2.json`、`eval/capability/capability-release-p1-v2.json` 和 `data/capabilities/diagnostic-runtime-release-p1-v2.json`。证据固定到 revision `commit-9c1ae230eaebd5ec4df76d5a87537e2f35defab0`、chunk `13991b83-352c-4c30-8807-47d153674b8d`、chunk SHA-256 `8b26ad4d922728d9a7b0c7805b8bb296602bf1f32faa246af6e4dcf611ab6cf9` 与 source SHA-256 `50577f3823ce0dac161f868cd7ae2490eae5f792045391197bffa2497fcc9a78`。来源 manifest 补齐 `applicable_firmware_families=["klipper"]`，与已存在的 active revision 一致，没有改变人工审核或外发许可。

`make p1-capability-eval-v2` 已通过 17/17 条 case、status accuracy 1.000，并重新检查 R10 的 3 条 supported 与 57 条非支持样例。候选 release `r10-v4-p1-candidate-v2-2026-08-30` 保持 `candidate`，未替换 `r10-v4-initial` published runtime。详细复核记录见 [P1 批次 D 验收](evaluations/p1-capability-release-v2-2026-08-30.md)。

## 接下来的有序工作

1. 由真实人工审批人针对最新 v2 的来源范围、17 条冻结 case、风险说明与 release 哈希完成复核；只有收到明确批准后，才可以生成新的 `published` 声明并单独验证启动切换。
2. 若尚未获得审批，不继续扩张支持范围；下一次 P1 只能从 R10 coverage queue 中选择有明确用户价值、已批准许可证和直接证据的资料，先完成来源治理与冻结 case，再创建新的候选版本。
3. P3 公开部署仍需用户明确授权并接受 ADR 0015 的实际域名、secret store、备份恢复和访问控制治理；在此之前保持本机原生交付。
4. 多 Agent、设备控制、G-code、固件刷写和自动维修不进入后续开发队列，除非有新的 ADR、独立安全回归和明确授权。

## 已完成：P1 批次 A——受控诊断附件

支持小型文本配置与日志上传，并关联诊断会话或工单。Go 负责权限、媒体类型、大小、哈希、状态和审计；MinIO 保存原始字节；River 执行有限校验。附件不会自动进入 Agent、知识库或外部 Provider。

退出条件：正常上传、幂等、越权、无效类型、超限、对象缺失、失败重试和前端多状态均有自动化测试。

## 已完成：P1 批次 B——异步任务运营

复用 River 为管理员提供附件校验与知识处理任务的低敏状态查询、失败原因和受控重试。任务页面不能显示附件正文、用户问题、Prompt 或模型响应，也不能直接修改队列事实。

退出条件：管理员可安全重试失败任务；非法、越权、重复和不可重试操作返回稳定 Problem；Worker 重启和重复投递不产生重复业务副作用。

## 已完成的 P2/P3 业务批次

- `GET /v1/quality/release-provenance` 提供 release、manifest、评测和 evidence 哈希的管理员只读追溯视图；资料正文、评测问题和审核凭据不出接口。
- 诊断反馈增加复核候选聚合，维修结果增加管理员低敏摘要；两类结果都不会自动写回知识库、评测集或能力清单。
- 工单队列支持服务端 `sort=priority` 稳定游标、未分派提醒、工程师个人待办和详情处理时间线；继续使用 PostgreSQL 事件表和 SSE/轮询补偿。

当前没有待执行的其他 P2/P3 业务批次；P3 公开部署只完成研究提案，若未来确需部署，必须先接受 [ADR 0015](adr/0015-public-deployment-prerequisites.md) 并补齐实际环境、安全与恢复证据。后续新增能力仍需先更新本页、开发计划和对应 ADR，再进入契约与测试门禁。

## 本轮不做

- Docker/Compose、Redis、Kafka、RabbitMQ、Elasticsearch、Qdrant、WebSocket；
- 图片分析、附件自动外发、自动知识写回、真实设备控制和自动维修；
- 为清零 coverage gap 而无目标扩充资料。
