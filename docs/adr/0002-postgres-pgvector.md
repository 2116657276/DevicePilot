# ADR 0002：PostgreSQL 与 pgvector 作为唯一数据平面

- 状态：已接受
- 日期：2026-08-02

## 背景

原始草案同时使用 MySQL 和 Qdrant，业务事实与检索索引容易出现双写、版本漂移和本机启动复杂度。当前本机已有 PostgreSQL、pgvector 和 MinIO，项目也需要事务、全文检索、向量检索和审计关联。

## 决策

所有业务表、文档元数据、chunk、`tsvector`、pgvector、审批、事件、审计和 River 任务都使用 PostgreSQL。MinIO 只保存原始文件和附件。混合检索使用 PostgreSQL 全文检索和 pgvector，引用以 revision/chunk 关系校验。MySQL、Qdrant 永久排除。

## 后果

部署、备份、事务和对账更简单，初期需要认真设计索引、向量维度和大文件边界。向量查询规模增长后先优化 PostgreSQL 索引、分区、批量导入和查询计划，不以新增向量数据库作为默认扩展。

## 拒绝的方案

不维护第二套向量事实，不把 PostgreSQL 作为临时过渡后再迁移 Qdrant，也不把 MySQL 作为业务库。任何未来改变都必须证明当前方案的可测瓶颈并新建 ADR。
