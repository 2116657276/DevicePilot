# ADR 0012：R11-A 能力安全闭环校正

- 状态：已接受，P0—P2 实施完成并通过核心语义门禁；Node/audit/bundle/tool 风险递延
- 日期：2026-08-20
- 关联：ADR 0011（能力范围感知、证据优先的 Agentic RAG）、ADR 0010（Pi Runtime）
- 实施计划：[R11-A Capability Safety Closure](../superpowers/plans/2026-08-20-r11-a-capability-safety-closure.md)

## 背景

首轮 P0—P2 为项目建立了 manifest、Go resolver、诊断结果摘要、前端范围展示和离线发布评测。重新运行 `make check` 与相关测试均可通过，但复核发现这些门禁主要覆盖结构和正向样例，未覆盖产品必须成立的四个语义条件：R10 coverage gap 必须 handoff；同一会话的补答必须改变结构化决策；证据必须在生成前受 capability 约束；发布评测必须绑定完整来源与运行时 provenance。

典型假绿灯是 R10 的 `r10-klipper-01`：样例明确要求 `coverage_gap + handoff`，问题却包含“Voron V2.4”“Klipper”“配置”，当前宽泛意图词会将它导向 supported。类似地，当前证据门只判断返回引用数量，任意已批准且设备可见的引用都可能通过；发布评测只比较 manifest/dataset 标识，不能证明来源版本和工具版本一致。

## 决策

### 1. 保持知识覆盖，收紧能力 claim

当前 3 条 supported 继续作为唯一首发承诺域，R10 coverage gap 继续作为边界域，不为本次整改新增机型、资料或能力。resolver 从自由文本宽泛关键词改为“显式 capability claim + 精确设备/固件别名 + 负向边界规则”；失败症状、未知型号、固件冲突和未发布意图不得被“配置”“校准”等词覆盖。

R10 冻结基线必须在完整 gap/negative 集上回归，并断言 boundary/needs_clarification 不调用 Pi。冻结基线的 exact-count 校验只用于证明当前 R10 快照未被改写，不能作为未来扩展 manifest 的通用限制。

### 2. Go 管理有限的 Capability Decision State

诊断会话保存固定上限的已确认事实、固件族、问题类别、能力 ID、待补字段和轮次。服务端从历史诊断结果中提取这些结构化字段，不传递完整原始对话或模型思维过程。补答只能填充明确字段；超过上限、字段冲突或历史缺失时重新澄清。

当内部 Agent 需要接收状态时，使用 `agent.request.v3` / `agent.result.v3`，不在 `agent.request.v2` 中静默扩展字段。公开 `/v1` API 不因内部协议升级而变化；任何公开字段变化必须先更新 OpenAPI。

### 3. 生成前创建并绑定 Evidence Packet

Go 在 `supported` 决策后立即从 manifest 生成 `evidence-packet.v1` policy，至少绑定 capability、manifest、source ID、revision、source hash、knowledge layer、适用品牌/型号/固件、chunk ID 和 chunk hash。MCP 检索使用 direct-evidence 与 source/revision 约束；Pi 只能返回本轮证据索引。

Go 在持久化前同时执行现有可见性/citation 校验和 packet 绑定校验。任一 citation 不匹配、缺失、冲突或超出适用范围，结果都转换为 handoff，且不生成 work-order draft。Evidence packet 只保存摘要和哈希，不保存思维过程或未授权正文。

### 4. 使用不可变发布包

发布评测必须携带并校验 manifest 内容哈希、数据集/用例集哈希、来源审核与适用范围、Embedding snapshot、Agent Runtime、模型、Prompt 和 tool registry 版本。API 启动时验证同一发布包；任何来源待审核、范围不一致、版本漂移或评测绑定缺失都失败关闭。

发布流程保持：

```text
approved source/revision
  → candidate capability manifest
  → frozen boundary + supported evaluation
  → immutable release bundle
  → human review
  → active manifest
```

用户反馈和工单结论只能形成脱敏候选，不能自动修改活动 manifest。

## 后果

该决策不增加新的基础设施或在线 Agent 数量，但会增加少量状态类型、内部契约、证据 policy 和负向评测。系统的主要产品创新从“扩大工具/Agent 数量”转为“可解释的能力边界 + 证据包 + 可撤回的能力发布单元”。R11-A P0—P2 已通过核心语义门禁；Node 版本偏离、前端依赖审计/bundle 和 unavailable tool 仍是明确递延项。长期可在单 Agent 通过复杂集对照后再评估 Team。

## 验收门槛

- 全量 R10 coverage gap/negative 不得返回 supported，且 Agent 调用数为 0。
- 同一会话的首次追问和补答必须通过结构化状态完成闭环，不重复要求已确认字段。
- 非 manifest 绑定的 citation、revision、chunk 或 hash 必须 handoff。
- 发布报告必须包含完整 provenance 快照，变异来源和版本必须失败关闭。
- `make check`、能力门禁、OpenAPI 门禁和声明的 Node 24 检查均有新鲜输出；npm audit、bundle 和 unavailable tool 风险单独记录，不得被静默为已解决。
