# P2 诊断工作台可维护性评估（2026-08-28）

## 结论

P2 批次 A 已完成前端实现并通过完整质量门禁，目标是降低诊断主页面的职责耦合并补齐请求失败后的恢复路径。实现不改变公开 API、数据库结构、Go 的业务写入职责、Pi Runtime 的工具边界或现有 React/Ant Design 技术选型。

## 实现范围

- `DiagnosticWorkspace` 保留页面级编排、查询组合和会话状态连接，不再内嵌设备能力、诊断输入和工单协作的全部视图细节。
- `DeviceContext` 只展示设备身份与服务端投影的诊断能力，并明确提供能力查询失败的重试入口；前端不自行推断设备是否支持某项能力。
- `DiagnosticComposer` 负责问题输入、附件选择、follow-up 问题、新会话和发送动作，使用显式 props 与回调连接会话 hook。
- `WorkOrderRail` 负责草稿确认、协作时间线和工单连接状态展示；它不拥有工单 mutation 或查询生命周期。
- `useDiagnosticSession` 保存最近一次规范化请求，仅在诊断发送失败时暴露“重试上一轮”。重试复用原会话意图的幂等语义；确认工单或提交反馈失败不会误触发诊断重试。
- `workspaceLabels` 集中维护流状态、工单状态、固件族和能力意图展示文案，避免多个页面重复映射。

## 验证范围

本批次新增或扩展的测试覆盖：设备/能力查询错误与重试、P1 固件/主板能力标签、空问题不可发送、follow-up/新会话/发送回调传递，以及诊断请求失败后的显式重试闭环。当前局部验证已通过：

```text
npm test       19 个测试文件，58 条用例通过
npm run typecheck       通过
npm run lint            通过
```

批次退出门禁已通过：

```text
make web-quality
make check
git diff --check
```

其中 `make web-quality` 继续包含构建、bundle budget、Lighthouse、Mock E2E 和窄屏视觉回归；真实 PostgreSQL/MinIO 集成回归不作为普通前端开发的隐式前置条件，放入下一阶段的显式交付证据批次。

本轮门禁结果包括：Lighthouse 三轮中位数的 performance、accessibility、best-practices 均为 100；Mock E2E 5/5；视觉回归 9/9；仓库级 `make check` 中 Go、Agent Runtime、Python、前端和依赖漏洞扫描均通过。

## 收益

页面编排层的状态边界更容易审查，组件可以在不启动完整工单旅程的情况下进行回归；失败重试让演示和实际用户操作都有明确恢复路径，同时不增加新的后端写接口或重复业务事实。集中标签映射也使 P1 能力的展示文案与服务端能力意图保持一致。

## 风险与后续

拆分增加了少量文件和 props 传递，若继续无目标细分会造成形式化复杂度；后续只在出现新的独立状态边界或测试收益时再拆分。完整前端门禁已验证窄屏、轮询降级和视觉稳定性，下一步进入阶段 3，补充受控的真实依赖集成回归、迁移兼容检查和 CI 证据归档。P1 candidate 在人工发布复核完成前仍不得替换 `r10-v4-initial` published runtime。
