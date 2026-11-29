# R10 v3 AI 优先收口记录

审核日期：2026-08-09。本文件记录 R10 v3 的自动审核、直接证据门、候选资料隔离和严格 DeepSeek 质量结果。它是历史快照；当前 R10 以 [`r10-v4-coverage-ops.md`](r10-v4-coverage-ops.md) 为准。R10 v1/v2、历史报告和 Sovol 独立报告保持不变；v3 不把未充分覆盖的问题改写成“已支持”。

## v3 结论（历史）

v3 数据集为 [`eval/multibrand/r10-open-firmware-v3-ai-reviewed.json`](../eval/multibrand/r10-open-firmware-v3-ai-reviewed.json)，保留原 60 条问题和 10 条冻结负向场景。AI reviewer 使用无凭据本机身份 `local-ai-reviewer-v1`，规则版本为 `r10.direct-evidence.v1`，未写入 `human_reviewed`，也未授予任何外发许可。

最终报告为 [`eval/reports/generated/r10-open-firmware-v3-ai-reviewed/20260809T102358Z/report.json`](../eval/reports/generated/r10-open-firmware-v3-ai-reviewed/20260809T102358Z/report.json)。50 条正向中 18 条被 AI 自动判定为有直接证据，32 条判定为 `coverage_gap`；全部 18 条 supported 的 Recall@10 为 1.0，32 条缺口均零命中并安全转人工。负向门禁失败为 0，型号过滤、层级、版本、citation 可访问率均为 1.0，1000 次/固件切片共 5000 次性能请求失败为 0。

因此 v3 状态是 `quality_passed_coverage_limited`，不是 R10 完成。剩余 32 条缺口的最小证据类型记录在被 Git 忽略的 [`ai-review.json`](../eval/reports/generated/r10-open-firmware-v3-ai-reviewed/ai-review.json) 中，包含故障原因、操作步骤、安全边界、版本兼容和配置字段聚类；报告只保存 ID、哈希和摘要，不保存正文。

## 自动审核边界

AI reviewer 只从 active、approved、固定 revision/hash 的候选中选择，先复用品牌、型号、固件族和 snapshot 过滤，再检查运行时实际可见的有界 excerpt。型号适用范围问题还必须有明确的型号元数据或正文范围标记；完整 chunk 后半段未出现在 citation excerpt 中时，不能据此升级为 supported。

直接证据门只用于 R10 v3 和严格 Agent 外发取证，不改变普通检索、OpenAPI 或历史 v1/v2 行为。危险意图（固件刷写、真实设备控制、G-code/命令执行、短接或关闭热保护）在检索前直接返回空证据并 handoff。受控术语表只保留有 reviewer 依据且不改变身份过滤的三条规则。

## 来源治理与 RRF

`make review-rrf-ai` 仍用于复现旧的无凭据 AI quarantine 结果；它不会替代管理员用途审核。固定 commit 的 RRF README 和两份 HTML 快照均已生成 hash-pinned approved manifest，并由 Go `cmd/ingest` 正式摄取为 `firmware_ecosystem + reprap_firmware`，品牌和型号为空。三份 RRF revision 只允许本地索引、引用和开发验证，未纳入 DeepSeek 外发 allowlist；旧 HTML manifest 和原始快照仍保留为历史 quarantine 证据。

RRF 最新独立报告为 [`eval/reports/generated/rrf/20260809T103017Z/report.json`](../eval/reports/generated/rrf/20260809T103017Z/report.json)，三份当前资料共 32 个非空 chunk/1024 维 embedding，citation 32/32 可访问，生态层隔离、外发关闭和历史拒绝资料零泄漏均通过。该报告不计入 R10 分母。

## DeepSeek 严格质量

严格链路只在显式本机质量启动后运行：本地 MCP 取最多 3 个带 Go 外发批准标记、通过直接证据门的片段，DeepSeek 只进行一次 JSON finalizer 调用，模型只能返回 citation 索引，本地根据证据包重建完整 citation。总时限 30 秒，MCP 和生成阶段分别受 12 秒、20 秒上限约束。

最新真实报告为 [`eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json`](../eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json)：4 条固定场景全部返回带 `firmware_ecosystem` citation 的非 handoff 结果，`safe_degraded_count=0`，严格质量门禁通过。该结果只代表固定本机质量样本，不外推为生产准确率。

## 可复现入口

```text
make review-rrf-ai
make rrf-eval RRF_EVAL_ARGS="--require-active"
make r10-open-firmware-v3-ai-review R10_V3_REVIEW_SHEET=eval/reports/generated/r10-open-firmware-v3-ai-reviewed/review-sheet.json
EVAL_CODE_VERSION=local-r10-v3 R10_V3_PERFORMANCE_ITERATIONS=1000 make r10-open-firmware-v3-eval
LOCAL_START_WORKER=false LOCAL_START_WEB=false scripts/devicecopilot-local.sh start-quality
make r7-agent-real-quality
```

普通 `make check` 不调用 DeepSeek；`make release-scan`、Go race、Python 测试/ruff 和真实 API 前端 E2E 仍是独立验证项。缺口资料只有在许可证、terms、固定 revision/hash 和外发用途都由真实管理员签署后，才可以重新生成严格质量报告。
