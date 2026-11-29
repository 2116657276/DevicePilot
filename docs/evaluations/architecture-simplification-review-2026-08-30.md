# 2026-08-30 架构减法审查与后续边界

## 结论

本轮不需要新增 Agent 框架、缓存、消息中间件、容器编排或第二数据平面。当前的 Go 控制面、PostgreSQL + pgvector、MinIO、River、Python 离线数据服务和单 Pi Runtime 已能覆盖项目目标；继续堆叠技术名词只会削弱可解释性。真正应收敛的是能力声明的单一事实来源、内部协议的兼容债务，以及候选发布与公开交付的人工治理边界。

## 已实施的收敛

| 问题 | 收敛措施 | 收益 | 残余风险 |
| --- | --- | --- | --- |
| manifest intent、Go 关键词与前端中文标签各自维护 | Go 领域层建立封闭 intent 目录；每个 intent 同时定义稳定显示名和显式匹配 claim，manifest 中出现未知 intent 会在加载时失败。 | 新能力不能只修改 JSON 而遗漏安全匹配或界面展示；前端不再复制 intent→中文名映射。 | 当前仅提供中文显示名；若引入多语言，应在公开契约中显式设计 locale，而不是恢复前端猜测。 |
| 固定澄清文案随能力扩展而陈旧 | resolver 从当前精确型号的 manifest 切片生成可选问题类型。 | P1 v2 的“配置参考范围”等新能力会自动出现在澄清路径，且顺序与 manifest 一致。 | 关键词仍是刻意保守的显式 claim，不应替换为模糊分类器。 |
| 非 `supported` 切片可能在 resolver 最终选择后被隐式提升 | 最终选择再次校验 manifest status；`boundary` 和 `needs_clarification` 永不返回可调用 Agent 的 capability。 | future manifest 即使包含负向/待澄清切片也保持失败关闭，Pi 调用条件更清晰。 | 混合、重叠切片的优先级尚未成为当前产品需求；新增此类能力时必须先添加专门的歧义评测。 |
| ADR 0010 仍描述 v2 作为生产 Go 协议 | ADR、架构文档和 Runtime 说明统一为当前 v3 主路径，并明确 v2 是暂存兼容面。 | 文档不再把历史协议误写为当前架构。 | v2 路由仍实际存在，不能把文档修正误当作下线完成。 |
| 同一结果 schema 同时校验 v2/v3，却以 v2 命名 | 生产 Runtime 改用中性的 `AgentResultSchema` / `AgentResult`；旧 v2 名称仅保留为兼容测试别名。 | v3 代码不再传播历史协议名，兼容层的范围更容易审计。 | 请求侧 v2 union 与路由仍需在人工批准的迁移中一起退役。 |

## 有意保留的显式重复

P1 v1 与 v2 分别保存 manifest、case set 和 runtime declaration，看似有重复，但它们是不可变的候选发布包和历史复现证据。把它们折叠成“最新候选”的可变配置，反而会丢失人工审批时所需的哈希、case 分母和来源绑定。因此当前只保留显式命令入口，不引入动态候选选择器或隐式覆盖规则。

同理，当前本机原生交付不应为了“看起来完整”加入 Docker、Compose、Redis、Kafka、Qdrant、WebSocket 或多 Agent。它们既不能替代人工发布审核，也不能改善当前有限能力范围的证据质量。

## 必须人工决定的后续项

1. **Pi v2 兼容端点退役。** 仓库内的 Go 调用已全部为 v3，但 Runtime 仍接受 `/internal/v2/agent/run`，旧 TypeScript 契约测试也依赖它。删除前需要负责人确认没有外部调用方、给出迁移/下线日期，并把旧测试迁移为 v3 或归档为离线兼容工件。没有这份盘点，直接删路由是破坏性变更，不自动执行。
2. **P1 candidate v2 发布。** 17 条确定性 case 通过证明 resolver/release 契约，不等于资料适用范围已获真实人类确认。审批人必须复核来源、许可证、Ender-3 S1 + Klipper 范围和不可变哈希，随后才可生成新的 `published` runtime declaration。
3. **公开部署。** ADR 0015 仍是未接受提案。域名、TLS/代理信任、secret store、备份恢复负责人、日志留存和访问控制都属于实际环境决策；在明确授权前保持本机交付，不创建表面化 Docker 或公网入口。

## 建议顺序

在上述人工决策完成前，后续自动化开发只应围绕已发布范围做低风险维护：保持 `make check`、`make web-quality`、`make release-scan` 和候选 release 评测为可复现证据；为未来能力扩展补充精确 scope、负向 case 和 source provenance；不要自动把 candidate、资料、模型输出或用户反馈升级为业务事实。人工完成 v2 调用方盘点后，再单独立项协议下线；人工完成 P1 审批后，再单独生成发布声明；人工接受 ADR 0015 后，才开始部署实现。

## 本轮验证（2026-08-30）

| 命令 | 结果 |
| --- | --- |
| `make check` | 通过：能力/发布门禁、Go test/vet/race/vuln、迁移/OpenAPI、Python 41 tests、Pi Runtime 101 tests、前端 58 tests 与构建均通过。 |
| `make web-quality` | 通过：包体积门禁、Lighthouse 三项中位数均为 100、5 条浏览器流程和 9 条视觉回归通过。 |
| `make release-scan`、`git diff --check` | 通过。 |
| `make p1-capability-eval` | v1 candidate 12/12 通过，`status_accuracy=1.000`。 |
| `make p1-capability-eval-v2` | 当前 v2 candidate 17/17 通过，`status_accuracy=1.000`。 |
