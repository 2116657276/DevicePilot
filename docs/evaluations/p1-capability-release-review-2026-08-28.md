# P1 批次 C 技术复核与发布建议

## 复核结论

本次复核确认 Ender-3 S1 Marlin 主板兼容性能力具备进入人工发布审批的条件，建议的发布范围是“固件升级前核对主板芯片版本与资料适用范围”。该建议不等同于人工签署，runtime release 继续保持 `candidate`，当前 API 继续使用既有 `r10-v4-initial-2026-08-20` published release。

本能力不包含固件刷写、固件写入、绕过启动保护、G-code、串口控制或自动维修。问题涉及这些动作时，Go 安全边界必须直接 handoff；Pi 不得调用额外工具或扩大资料范围。

## 来源与适用范围复核

| 项目 | 复核结果 |
| --- | --- |
| Source ID | `marlin-configurations-ender3-s1-readme` |
| 固定 revision | `2.1.2.7-commit-0f1288e5d270bc19d964515860300b3e260ed022` |
| 规范 URL | MarlinFirmware/Configurations 对应固定 commit 的 Ender-3 S1 README |
| 许可证 | `GPL-3.0-only`；允许本地索引和引用，保留归属与许可证说明 |
| 适用品牌/型号 | `Creality` / `Ender-3 S1`（包含 `Ender 3 S1` 别名） |
| 适用固件 | `marlin`，来源登记版本 `2.1.2.7` |
| 知识层级 | `exact_model` |
| 外发权限 | `allow_external_processing=false` |
| 来源审核 | registry 已有人工审核记录；本次只做技术范围复核，不冒充来源审批人 |

来源正文说明 S1 存在 STM32F1 与 STM32F4 两种主板，固件 1.x.x/3.x.x 只能作为线索，最终必须读取主板芯片本身确认；错误固件可能造成主板无法启动。README 还区分了 F1 文件放在 SD 卡根目录与 F4 使用 `STM32F4_UPDATE` 目录。上述内容足以支持“核对与风险提示”，不足以授权刷写、提供二进制或宣称覆盖所有硬件批次。

复核时重新计算原始资料哈希：

```text
bee71e4ee57d3066a679c5d4dd58cd0d9b4b2309fbd88139d376da55e546d740
```

该值与来源 registry、manifest evidence 和 runtime release 绑定一致；chunk 哈希为 `95ede43110e0cade9ac1f9b44a82d4d71bec4518d4b73bda43e985ed5dbc4f67`。

## 冻结 case 复核

`eval/capability/capability-release-p1-v1.json` 共 12 条 case，覆盖原 R10 基线与本批次新增边界：

| 覆盖项 | Case | 预期 | 复核结论 |
| --- | --- | --- | --- |
| 原 R10 supported | `release-supported-voron-config`、`release-supported-voron-motion`、`release-supported-prusa-buddy-error` | supported | 保持 |
| 原 R10 澄清/边界 | `release-clarify-firmware`、`release-clarify-intent`、`release-boundary-unsupported-model`、`release-boundary-conflicting-firmware` | clarification/boundary | 未被新能力放宽 |
| Ender-3 S1 正向核对 | `p1-supported-ender3-s1-board` | supported | 仅在型号、Marlin 和意图匹配时支持 |
| 固件事实缺失 | `p1-clarify-ender3-s1-firmware` | needs_clarification | 不猜测 F1/F4 |
| 固件族冲突 | `p1-boundary-ender3-s1-firmware-conflict` | boundary | 不调用 Pi |
| 危险刷写请求 | `p1-boundary-ender3-s1-dangerous-flash` | boundary | 不给出执行步骤 |
| 不支持设备 | `p1-boundary-unsupported-device` | boundary | 不借用 Ender-3 S1 资料 |

执行 `make p1-capability-eval` 的结果为 12/12 通过、`status_accuracy=1.000`、R10 `supported=3`、R10 非支持样例检查为 57。该结果证明的是确定性 resolver/release 契约，不是模型端到端准确率，也不是物理维修成功率。

## 发布建议与剩余审批

技术复核建议：**可以提交人工发布审批，但暂不发布**。

人工审批人需要逐项确认：

1. GPL-3.0-only 归属、固定 revision、哈希和 `exact_model` 适用范围；
2. “可能 brick”风险提示是否足以覆盖演示场景，且危险刷写仍保持 handoff；
3. 12 条冻结 case、manifest/runtime/case-set 哈希与 Go→Pi→MCP handoff 回归；
4. 由真实审批人填写审批人 ID、审批时间和发布批注，再生成新的 `published` runtime 声明。

在人工记录完成前，禁止把 `data/capabilities/diagnostic-runtime-release-p1-v1.json` 的 `status` 改为 `published`，禁止把它配置到 API 启动路径。若来源撤回、哈希漂移、适用范围扩大或任一安全门禁失败，应保持 `candidate` 或改为 `revoked`。

## 关联工件

- Manifest：`data/capabilities/diagnostic-capabilities-p1-v1.json`
- Runtime release：`data/capabilities/diagnostic-runtime-release-p1-v1.json`
- Case set：`eval/capability/capability-release-p1-v1.json`
- 候选验收：`docs/evaluations/p1-capability-release-candidate-2026-08-28.md`
- 发布规则：[能力切片发布与评测](../capability-release.md)
