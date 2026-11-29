# 当前工作优先级

本文是短期执行队列，不重复已完成阶段的设计细节。完整阶段计划见 [当前开发计划](development-plan.md)，完成事实见 [进度审计](progress-audit.md)。

## P0：前端诊断主旅程

优先让首次体验者完整走通“选择已有设备或明确创建 → 发起诊断 → 补答缺失字段 → 理解范围/证据/下一步 → 提交三态反馈”。重点是 loading、empty、error、retry、已保存反馈、boundary handoff 和窄屏/键盘可达性；不变更 capability、资料、Go 业务决策或数据库结构。

退出条件是主旅程不存在不可恢复的空白/失败状态，并有少量覆盖高价值交互的前端测试。

## P1：简历级可复现证据

补一条 Voron 标杆的 mock browser flow，以及报告 → 质量 API → 管理员页的契约回归。展示控制面 P50/P95、工具数、Token 和成本时，必须连同 dataset、published release、运行环境和“Fixture 非 SLA”边界一起展示。依赖审计和 bundle 只在有明确回归验证时处理。

## P2：观察性产品反馈

完善管理员对 `resolved`、`still_investigating`、`needs_handoff` 聚合的阅读体验和小样本提示。反馈只能形成人工 review 候选，不能自动写入知识库、评测集、manifest、来源 registry 或发布包；继续保持无 capability/user/message 等高基数 Prometheus 标签。

## 明确不做的事项

- 不为清零 47 条 `coverage_gap` 而无目标扩资料；每个新增切片必须走独立发布流程。
- 不上线 Team、GraphRAG、Redis、Qdrant、真实设备控制或自动维修；Team 的条件见 [ADR 0011](adr/0011-capability-aware-evidence-first-agentic-rag.md)。
- 不把 Fixture、历史报告、少量真实调用或用户观察数据包装成生产准确率、SLA 或维修成功率。

## 每轮最低验证

前端改动先跑对应 Vitest/typecheck/build；跨契约或报告改动再跑：

```bash
make portfolio-quality
make check-openapi
make release-scan
make check
```
