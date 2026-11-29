# P1 批次 C 候选发布验收记录

## 结论

Ender-3 S1 Marlin 固件/主板兼容性核对已完成候选发布门禁。候选 runtime release 为 `r10-v4-p1-candidate-2026-08-28`，状态保持 `candidate`，未替换当前 `r10-v4-initial-2026-08-20` published release，也未改变 R10 v4 的 3 条 `supported` 与 57 条非支持样例基线。

该能力只允许在固件升级前核对 STM32F1/F4 主板版本和适用范围。固件刷写、固件写入、绕过保护、G-code 和真实设备控制请求由 Go 安全边界 handoff，不会交给在线 Agent 执行。

## 可追溯绑定

- Manifest：`data/capabilities/diagnostic-capabilities-p1-v1.json`
- Case set：`eval/capability/capability-release-p1-v1.json`
- Runtime release：`data/capabilities/diagnostic-runtime-release-p1-v1.json`
- Dataset：`r10-open-firmware-v4-coverage-ops`
- Source：`marlin-configurations-ender3-s1-readme`
- Source revision：`2.1.2.7-commit-0f1288e5d270bc19d964515860300b3e260ed022`
- Source SHA-256：`bee71e4ee57d3066a679c5d4dd58cd0d9b4b2309fbd88139d376da55e546d740`
- Chunk：`dc347a13-5015-4abd-8b2c-5f8ba8ccee28`
- Chunk SHA-256：`95ede43110e0cade9ac1f9b44a82d4d71bec4518d4b73bda43e985ed5dbc4f67`
- Manifest content SHA-256：`6f62c67343b9a9d3322e20ffbf03e8f6d5367670191dee332d1abe147efe4985`
- Case-set SHA-256：`2084361603d3fbca4986706a54d50fcb3b4acc275cb5fe6871e6ca242cea00f6`

来源登记同时声明适用固件族 `marlin` 与版本 `2.1.2.7`，与数据库 active revision 和 evidence citation 一致。证据正文仍只保留在既有知识库；manifest 和报告只保存来源、版本、哈希、范围及引用标识。

## 冻结门禁结果

执行命令：

```bash
make p1-capability-eval
```

本地结果：

```text
capability release: passed; release=r10-v4-p1-candidate-2026-08-28; status=candidate; manifest=r10-v4-p1-candidate; dataset=r10-open-firmware-v4-coverage-ops; cases=12; status_accuracy=1.000; r10_supported=3; r10_boundary_checked=57
```

12/12 个 case 通过，状态准确率为 1.000；新增能力覆盖 supported、firmware 缺失澄清、固件族冲突、危险刷写和不支持设备边界。报告默认写入被 Git 忽略的 `eval/reports/generated/capability-release-p1-v1/report.json`，不包含问题原文、引用正文、Prompt 或模型思维过程。

## 发布前剩余动作

候选状态不能由脚本自动升级。发布前需要人工复核来源许可证和适用型号、风险说明、12 个冻结 case、manifest/runtime 哈希以及 Go→Pi→MCP 的安全 handoff 回归；完成后再生成带审批人和审批时间的新 `published` runtime 声明。若来源撤回、哈希漂移或任一门禁失败，应保持 `candidate` 或改为 `revoked`。
