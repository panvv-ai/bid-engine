-- Stage 0：LangGraph 底座 · 系统级 Embedding 模型配置迁移
-- 约束：严禁使用外键约束；支持在已存在 system_llm_config 表的环境中增量执行。

ALTER TABLE `system_llm_config`
  ADD COLUMN `model_type` varchar(32) NOT NULL DEFAULT 'chat' COMMENT '模型类型：chat=对话模型，embedding=向量模型' AFTER `name`,
  ADD COLUMN `embedding_dim` int NOT NULL DEFAULT 0 COMMENT '向量维度（仅 embedding 生效，0=由模型决定）' AFTER `max_output_tokens`,
  ADD INDEX `idx_system_llm_config_type_sort` (`model_type`, `sort`, `id`);
