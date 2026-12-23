-- 标擎素材库 v2：统一投标资产主表 material_asset（严禁使用外键约束）
-- 支持五大资产类型：qualification / performance / personnel / product / template
CREATE TABLE IF NOT EXISTS `material_asset` (
  `id` BIGINT NOT NULL AUTO_INCREMENT COMMENT '全局唯一资产ID',
  `user_id` BIGINT NOT NULL DEFAULT 0 COMMENT '归属用户ID',
  `company_id` INT NOT NULL DEFAULT 0 COMMENT '归属企业ID（个人账号为0）',
  `asset_type` VARCHAR(32) NOT NULL COMMENT '资产大类: qualification/performance/personnel/product/template',
  `sub_type` VARCHAR(64) NOT NULL DEFAULT '' COMMENT '资产子类: 如营业执照/体系认证/项目经理/软著/检测报告/原厂授权',
  `name` VARCHAR(255) NOT NULL COMMENT '资产名称',
  `description` TEXT COMMENT '业务描述或摘要',
  `tags_json` TEXT COMMENT '标签数组JSON',
  `attrs_json` MEDIUMTEXT COMMENT '按asset_type扩展的结构化业务属性JSON',
  `valid_from` DATE NULL COMMENT '有效期起',
  `valid_to` DATE NULL COMMENT '有效期止（到期预警与审标自动核验核心列）',
  `contract_amount` DECIMAL(18,2) NULL COMMENT '业绩合同金额/元',
  `project_date` DATE NULL COMMENT '业绩签订或验收日期',
  `ocr_status` VARCHAR(24) NOT NULL DEFAULT 'pending' COMMENT 'OCR状态: pending/processing/done/failed/skipped',
  `index_status` VARCHAR(24) NOT NULL DEFAULT 'pending' COMMENT '向量索引状态: pending/synced/failed',
  `indexed_at` DATETIME NULL COMMENT '最近一次向量同步时间',
  `last_error` TEXT COMMENT '最近一次OCR或索引失败原因',
  `status` TINYINT NOT NULL DEFAULT 1 COMMENT '1=正常 0=已归档',
  `legacy_type` VARCHAR(32) NOT NULL DEFAULT '' COMMENT '旧表来源类型（幂等迁移追踪）',
  `legacy_id` BIGINT NOT NULL DEFAULT 0 COMMENT '旧表来源ID（幂等迁移追踪）',
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_user_type_status` (`user_id`, `asset_type`, `status`),
  KEY `idx_company_type` (`company_id`, `asset_type`),
  KEY `idx_user_valid_to` (`user_id`, `valid_to`),
  KEY `idx_user_amount` (`user_id`, `contract_amount`),
  KEY `idx_user_project_date` (`user_id`, `project_date`),
  KEY `idx_legacy_ref` (`legacy_type`, `legacy_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='标擎统一企业/个人投标资产主表';

-- 1) 无损迁移企业资质（保持原 ID 与 created_at）
INSERT INTO `material_asset` (
  `id`, `user_id`, `company_id`, `asset_type`, `sub_type`, `name`, `description`,
  `ocr_status`, `index_status`, `last_error`, `status`, `legacy_type`, `legacy_id`,
  `created_at`, `updated_at`
)
SELECT
  q.`id`, COALESCE(q.`user_id`, 0), COALESCE(q.`company_id`, 0), 'qualification', '', q.`name`, COALESCE(q.`description`, ''),
  CASE WHEN q.`stage` = 'done' THEN 'done' WHEN q.`stage` = 'failed' THEN 'failed' ELSE 'pending' END,
  'pending', COALESCE(q.`last_error`, ''), 1, 'qualification', q.`id`,
  COALESCE(q.`created_at`, NOW()), COALESCE(q.`updated_at`, NOW())
FROM `material_qualification` q
WHERE NOT EXISTS (
  SELECT 1 FROM `material_asset` a WHERE a.`legacy_type` = 'qualification' AND a.`legacy_id` = q.`id`
);

-- 2) 无损迁移企业业绩（分配全局唯一新 ID，避免与资质 ID 冲突）
INSERT INTO `material_asset` (
  `user_id`, `company_id`, `asset_type`, `sub_type`, `name`, `description`,
  `ocr_status`, `index_status`, `last_error`, `status`, `legacy_type`, `legacy_id`,
  `created_at`, `updated_at`
)
SELECT
  COALESCE(p.`user_id`, 0), COALESCE(p.`company_id`, 0), 'performance', '', p.`name`, COALESCE(p.`description`, ''),
  CASE WHEN p.`stage` = 'done' THEN 'done' WHEN p.`stage` = 'failed' THEN 'failed' ELSE 'pending' END,
  'pending', COALESCE(p.`last_error`, ''), 1, 'performance', p.`id`,
  COALESCE(p.`created_at`, NOW()), COALESCE(p.`updated_at`, NOW())
FROM `material_performance` p
WHERE NOT EXISTS (
  SELECT 1 FROM `material_asset` a WHERE a.`legacy_type` = 'performance' AND a.`legacy_id` = p.`id`
);

-- 3) 无损迁移文档模板（分配全局唯一新 ID）
INSERT INTO `material_asset` (
  `user_id`, `company_id`, `asset_type`, `sub_type`, `name`, `description`,
  `ocr_status`, `index_status`, `last_error`, `status`, `legacy_type`, `legacy_id`,
  `created_at`, `updated_at`
)
SELECT
  COALESCE(t.`user_id`, 0), COALESCE(t.`company_id`, 0), 'template', '', t.`name`, COALESCE(t.`description`, ''),
  'skipped', 'pending', COALESCE(t.`last_error`, ''), 1, 'template', t.`id`,
  COALESCE(t.`created_at`, NOW()), COALESCE(t.`updated_at`, NOW())
FROM `material_template` t
WHERE NOT EXISTS (
  SELECT 1 FROM `material_asset` a WHERE a.`legacy_type` = 'template' AND a.`legacy_id` = t.`id`
);

-- 4) 将旧表里因 ID 碰撞错绑到 ID=1 的业绩图片与模板文档精确改绑至新的全局唯一 asset ID
UPDATE `material_image_info` img
JOIN `material_asset` a
  ON a.`legacy_type` = 'performance'
 AND a.`legacy_id` = img.`material_id`
 AND ABS(TIMESTAMPDIFF(SECOND, a.`created_at`, img.`created_at`)) <= 10
SET img.`material_id` = a.`id`
WHERE img.`material_id` <> a.`id`;

UPDATE `material_file_info` f
JOIN `material_asset` a
  ON a.`legacy_type` = 'template'
 AND a.`legacy_id` = f.`material_id`
 AND ABS(TIMESTAMPDIFF(SECOND, a.`created_at`, f.`created_at`)) <= 10
SET f.`material_id` = a.`id`
WHERE f.`material_id` <> a.`id`;

-- 5) 同步 bid_gen_project.template_material_id 指向新的模板 asset ID
UPDATE `bid_gen_project` p
JOIN `material_asset` a
  ON a.`legacy_type` = 'template' AND a.`legacy_id` = p.`template_material_id`
SET p.`template_material_id` = a.`id`
WHERE p.`template_material_id` > 0 AND p.`template_material_id` <> a.`id`;

-- 6) 同步 bid_gen_material_ref.material_id 指向新的 asset ID
UPDATE `bid_gen_material_ref` r
JOIN `material_asset` a
  ON a.`legacy_type` = r.`material_type` AND a.`legacy_id` = r.`material_id`
SET r.`material_id` = a.`id`
WHERE r.`material_id` > 0 AND r.`material_id` <> a.`id`;
