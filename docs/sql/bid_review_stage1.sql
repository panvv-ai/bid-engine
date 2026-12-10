-- Stage 1: 审标模块（bidreview）LangGraph 升级表结构变更
-- 规范：严禁使用外键约束，仅使用普通列与普通索引。

ALTER TABLE `bid_review_v2_checklist_item`
  ADD COLUMN `hitl_status` VARCHAR(32) NOT NULL DEFAULT '' COMMENT 'HITL 挂起状态：空/waiting_input/resumed' AFTER `review_status`,
  ADD COLUMN `hitl_payload` TEXT NULL COMMENT 'HITL 挂起上下文 JSON（thread_id/reason/checked_pages）' AFTER `hitl_status`,
  ADD INDEX `idx_br_item_project_hitl` (`project_id`, `hitl_status`);
