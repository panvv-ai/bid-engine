-- Stage 2: 评标 / 问标模块（bid_ask）表结构变更
-- 规范：严禁使用外键约束，仅使用普通列与普通索引。

CREATE TABLE IF NOT EXISTS `bid_ask_session` (
  `id` bigint NOT NULL AUTO_INCREMENT COMMENT '主键',
  `session_id` varchar(64) NOT NULL COMMENT '会话唯一标识',
  `user_id` bigint NOT NULL DEFAULT '0' COMMENT '用户ID',
  `company_id` bigint NOT NULL DEFAULT '0' COMMENT '企业ID（个人售前为0）',
  `scope_type` varchar(32) NOT NULL DEFAULT 'global' COMMENT '会话作用域: intel/analysis/global',
  `scope_id` bigint NOT NULL DEFAULT '0' COMMENT '关联业务ID（公告ID或解析项目ID，global为0）',
  `title` varchar(255) NOT NULL DEFAULT '' COMMENT '会话标题',
  `create_time` bigint NOT NULL DEFAULT '0' COMMENT '创建时间戳（秒）',
  `update_time` bigint NOT NULL DEFAULT '0' COMMENT '更新时间戳（秒）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_bid_ask_session_id` (`session_id`),
  KEY `idx_bid_ask_user_scope_updated` (`user_id`, `scope_type`, `scope_id`, `update_time`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='评标/问标多轮会话目录表';

ALTER TABLE `bid_analysis_v3_follow`
  MODIFY COLUMN `target_type` varchar(16) NOT NULL COMMENT '关注对象类型: field/clause/custom',
  MODIFY COLUMN `target_id` bigint NOT NULL COMMENT '关注对象ID（字段/条款ID；custom为唯一时间戳标识）';

ALTER TABLE `user_llm_config`
  MODIFY COLUMN `module` varchar(32) NOT NULL DEFAULT 'all' COMMENT '模块: all/bid_ask/bid_analysis/bid_generation/bid_review/material/prediction';
