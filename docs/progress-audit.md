# 当前进度与事实审计

审核日期：2026-08-10。本页记录当前工作区、已生成报告和本机验证的交叉核对结果；它不改写历史数据集、验收报告或来源 manifest。

## 审计结论

项目的业务链路、本机运行方式和前端工作台均可验证，R10 当前不是“完成”，而是 quality_passed_coverage_limited：已支持场景的检索质量、引用和安全门禁通过，但资料覆盖仍不足。当前本机数据库迁移版本为 12；审计读取到 37 个 active revision、630 个 chunk/embedding。它们是本机演示环境事实，不代表产品覆盖率、生产并发或 SLA。

## 当前证据

| 项目 | 最新事实 | 证据 |
| --- | --- | --- |
| R10 v4 | 3 supported、47 coverage gap、0 supported miss、0 coverage-gap failure、0 负向门禁失败；citation 4/4；5 个固件切片各 1000 次请求无失败 | [R10 v4 报告](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json) |
| 高风险覆盖队列 | 13 条：9 个 blocked_dependency、4 个 no_allowed_candidate；没有未审资料被激活 | [coverage queue](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/coverage-queue.json) |
| 严格 DeepSeek | 4 条固定质量场景通过，safe_degraded_count=0；只使用受控、已审批证据 | [严格质量报告](../eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json) |
| Sovol PDF | 解析、正文、页码、1024 维 embedding 和 citation 均通过独立验收 | [Sovol 报告](../eval/reports/generated/sovol-pdf/20260809T103020Z/report.json) |
| RRF | 三份资料以 reprap_firmware 生态层 active；32/32 citation、隔离与外发关闭通过 | [RRF 报告](../eval/reports/generated/rrf/20260809T103017Z/report.json) |
| 常规门禁 | make check、go test -race ./... -count=1 与 make release-scan 已在本次审计中通过 | 本地命令输出与 [本机运行手册](runbook.md) |

## 已验证的系统范围

Go 是业务事实和资料状态的唯一写入者；Python 只通过受限 HTTP/MCP 协议参与解析、Embedding 和 Agent 适配，不直接连接业务数据库。资料登记、哈希、范围、许可、审计、工单确认、幂等和引用校验均由 Go 控制面执行。前端使用 /login、/workspace 和 /operations；管理员控制台只能读取脱敏质量快照，不能从浏览器触发评测、资料摄取或外发许可。

已完成的阶段包括 R0–R9 的范围内交付，以及 R10 v1–v4 的资料覆盖与评测能力。R7、R10 v1–v3 的指标和报告仍然有效，但只描述各自冻结来源快照，不能代替当前 v4 结论。

## 仍需如实保留的限制

1. R10 仍有 47 条 coverage gap。v4 重新生成 reviewed decision 后，v3 的 18 条 supported 中仅 3 条仍满足当前直接证据门，因此两份快照不可作同比趋势。
2. 各型号中除 Ender-3 V2 外，大多是 limited 的配置或固件生态参考，不能描述为完整厂商维修资料。
3. 严格 DeepSeek 通过的是 4 条固定、受控样本；普通启动默认关闭 Agent/MCP，结果不能外推为真实维修准确率。
4. strict finalizer 的持久化名称仍是 deepseek_json_finalizer。它没有写能力或模型正文，但供应商名进入 Domain 与数据库约束，和供应商中立目标不完全一致；改名需要兼容迁移，本轮不修改持久化事实。
5. WebSocket、图片业务、真实设备控制、Docker 与生产级可观测性不在当前范围。

## 可以与不可以宣称

可以说明项目实现了可追溯资料摄取、PostgreSQL/pgvector 混合检索、型号/固件隔离、引用和 ACL 校验、只读 Agent、人工 handoff、工单确认、协作与本机质量验证。

不可以说明项目覆盖全部 3D 打印机、提供厂商认证维修知识、实现自动维修或真实设备控制，或以 R2/R7 历史指标和受控 DeepSeek 样本代表生产准确率、用户规模或 SLA。

当前处理顺序见 [当前工作优先级](current-priorities.md)，阶段状态见 [路线图](roadmap.md)。
