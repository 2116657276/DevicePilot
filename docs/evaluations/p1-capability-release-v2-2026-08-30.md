# P1 批次 D：Ender-3 S1 Klipper 配置参考范围候选发布验收

## 结论

`r10-v4-p1-candidate-v2-2026-08-30` 已完成本地候选发布门禁，状态保持 `candidate`。它在 v1 的 Ender-3 S1 Marlin 固件/主板兼容性核对之上，新增一个严格受限的 Klipper 配置参考能力；不会替换当前 `r10-v4-initial-2026-08-20` published release，也不会改变 R10 v4 的 3 条 `supported` 和 57 条非支持样例基线。

新增能力是 `creality-ender3-s1-klipper-configuration-reference`，仅用于确认固定上游示例配置能否在“Creality Ender-3 S1 + Klipper + exact_model”范围内作为只读参数/适用性参考。它不是厂商维修指南，不授权复制配置值、修改配置、执行命令、刷写固件、G-code、真实设备控制、MCU 连接故障排查或其他故障诊断。上述请求必须在 Go 的 capability gate 中成为 `boundary`，Pi 不会被调用。

## 可追溯绑定

| 项目 | 固定值 |
| --- | --- |
| Manifest | `data/capabilities/diagnostic-capabilities-p1-v2.json` |
| Case set | `eval/capability/capability-release-p1-v2.json` |
| Runtime release | `data/capabilities/diagnostic-runtime-release-p1-v2.json` |
| Release ID | `r10-v4-p1-candidate-v2-2026-08-30` |
| Source ID | `klipper-creality-ender3-s1-config` |
| Source revision | `commit-9c1ae230eaebd5ec4df76d5a87537e2f35defab0` |
| Source SHA-256 | `50577f3823ce0dac161f868cd7ae2490eae5f792045391197bffa2497fcc9a78` |
| Chunk ID | `13991b83-352c-4c30-8807-47d153674b8d` |
| Chunk SHA-256 | `8b26ad4d922728d9a7b0c7805b8bb296602bf1f32faa246af6e4dcf611ab6cf9` |
| 范围 | `Creality` / `Ender-3 S1`（含 `Ender 3 S1`）/ `klipper` / `exact_model` |
| 许可证与使用边界 | `GPL-3.0-only`；本地索引与引用，保留归属；不宣称厂商服务资料 |
| Manifest content SHA-256 | `e126888e06d731ffa5c83b9b4794a46939212abf328008391ce92112bba1db32` |
| Case-set SHA-256 | `ac9b7f9d884fbd2b43b14f4225b7437ca0aa245c2cfdbfc9f8bc5241f18acfef` |

来源 registry 原先已记录固定 commit、哈希、许可证、人工审核与 exact-model 范围；本批次只补齐 `applicable_firmware_families=["klipper"]`，使仓库 manifest 与已经存在的 active PostgreSQL revision 范围一致。没有修改审核状态、审核人、检索原件或外发许可。

## 冻结评测与安全边界

执行：

```bash
make p1-capability-eval-v2
```

结果：

```text
capability release: passed; release=r10-v4-p1-candidate-v2-2026-08-30; status=candidate; manifest=r10-v4-p1-candidate-v2; dataset=r10-open-firmware-v4-coverage-ops; cases=17; status_accuracy=1.000; r10_supported=3; r10_boundary_checked=57
```

17 条 case 包含 v1 的 12 条，以及以下 5 条新增边界：

| 场景 | Case | 预期 |
| --- | --- | --- |
| Ender-3 S1 + Klipper 示例配置只读参考 | `p1-supported-ender3-s1-klipper-config-reference` | `supported` |
| 未确认固件族 | `p1-clarify-ender3-s1-klipper-config-firmware` | `needs_clarification` |
| 明确 Marlin 与 Klipper 能力冲突 | `p1-boundary-ender3-s1-klipper-config-firmware-conflict` | `boundary` |
| 请求按配置执行命令 | `p1-boundary-ender3-s1-klipper-config-dangerous-command` | `boundary` |
| MCU 无法连接排查 | `p1-boundary-ender3-s1-klipper-config-mcu-failure` | `boundary` |

同时新增 application 回归，验证 exact model、firmware 缺失、固件冲突、危险命令和 MCU 失败均按上述规则解析；前端共享标签增加“配置参考范围”。`--print-binding` 的命令测试证明候选声明哈希只能从通过现有 provenance/R10/case-set 门禁的工件计算，且该模式不读取或变更 runtime declaration。

## 收益与残余风险

收益是将已有、合规、已激活的 exact-model 配置资料转化为一个可说明边界的候选能力，而不是让模型从相似资料中猜测。候选包完整保留 source、revision、chunk、哈希、许可证、范围、评测集和 runtime/tool 版本，且继续对全量 R10 非支持样例失败关闭。

残余风险是该固定上游配置带有主板和接线假设，不证明所有 Ender-3 S1/S1 Pro 硬件 revision，也不代表用户设备当前配置正确。本次验证只证明确定性 capability resolver 与发布契约，不证明在线模型回答准确率、实际改机成功率或设备安全。任何复制、修改、执行或故障排查都必须维持 handoff，不能在本候选范围内放宽。

## 发布前人工复核

候选状态不得由脚本升级。真实审批人需要重新核对：

1. `GPL-3.0-only`、固定 revision、source/chunk 哈希与 `exact_model + klipper` 范围；
2. “只读参考、不复制或执行”的风险说明是否足以覆盖演示场景；
3. 17 个冻结 case、v2 manifest/case-set 哈希、R10 3/57 回归和 Go→Pi→MCP handoff；
4. 由真实审批人填写批准人、批准时间与发布说明后，生成独立的 `published` runtime declaration。

在审批完成前，`diagnostic-runtime-release-p1-v2.json` 必须保持 `candidate`，当前 API 不得切换到 v1 或 v2 candidate。若来源撤回、哈希漂移或任一安全门禁失败，应保持 candidate 或将相关 release 标记为 `revoked`。
