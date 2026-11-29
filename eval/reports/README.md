# 评测报告

报告记录运行日期、代码版本、数据版本、来源 revision、Embedding 模型、指标、失败样本和人工复核结论。生成文件放在被忽略的 `generated/` 下，提交仓库的报告必须去除密钥、用户数据和未授权原文。

当前 R2 报告目录为 `generated/r2-ender3-v2-v1/20260802T150402Z/`，对应 60 条固定问题：50 条 Creality/Marlin Ender-3 V2 切片内问题，10 条无结果/转人工边界问题（含品牌隔离样本）。R4 受保护真实 smoke 的脱敏摘要位于被忽略的 `generated/r4-agent/`，只记录工具摘要、引用数量、错误分类和结果哈希状态；不要把任一报告当作 Agent 质量或跨品牌质量报告。

R5 确定性 Agent 报告由 `make r5-agent-eval R5_RUN_ID=<run-id>` 生成，最近一次为 `generated/r5-agent/20260803T130000Z/`，30/30 场景通过。该报告使用固定模型和内存隔离 Application 夹具，不能替代 PostgreSQL/MinIO 故障矩阵或真实 DeepSeek 抽样；报告目录被 Git 忽略，不应提交本机运行副本。

R5 故障矩阵由 `make r5-fault-matrix R5_RUN_ID=<run-id>` 生成，最近一次为 `generated/failure-matrix/20260803T143000Z/`，10 项通过、1 项 `blocked`、0 项失败。该入口自动读取项目 `.env`；F-01 已完成真实隔离 PostgreSQL 事务注入，F-11 仍需事件游标与 SSE 断线恢复实现，不能把这份部分报告当作完整 R5 门禁。

R9 本机原生交付验证由 `make local-verify` 生成，基线报告为 `generated/r9-local/20260806-local-baseline/`。报告记录迁移版本、active revision/chunk/embedding、BGE-M3 snapshot、健康检查、只读 HTTP P50/P95/吞吐、R7 检索指标、R8.2 事件指标和门禁步骤耗时；本机单实例性能不代表生产 SLA。报告不保存密钥、会话令牌、原始问题或完整模型响应。
