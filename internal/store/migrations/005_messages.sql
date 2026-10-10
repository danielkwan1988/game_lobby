-- 005_messages.sql — 站内消息与开发者申请
-- 与设计文档的差异（均为修正）：
--   1. developer_applications 的 UNIQUE(user_id) 改为 (user_id, status='pending') 语义：
--      文档限制每人只能有一条申请记录，导致被拒后无法再次申请（与 §5.5.2「可再次申请」矛盾）。
--      这里保留历史申请，改由应用层保证同一用户只有一条 pending。
--   2. messages 支持管理员回复：新增 parent_id 串联会话，reply_to 指向被回复消息
--   3. receiver_id 允许 NULL 表示「发给超级管理员组」，避免硬编码某个管理员 ID

CREATE TABLE IF NOT EXISTS `messages` (
  `id`          BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `sender_id`   BIGINT UNSIGNED NULL,
  `receiver_id` BIGINT UNSIGNED NULL,
  `parent_id`   BIGINT UNSIGNED NULL,
  `direction`   ENUM('to_admin','to_user') NOT NULL DEFAULT 'to_admin',
  `type`        ENUM('general','developer_apply','system') NOT NULL DEFAULT 'general',
  `subject`     VARCHAR(200)    NOT NULL,
  `content`     TEXT            NOT NULL,
  `status`      ENUM('unread','read','replied') NOT NULL DEFAULT 'unread',
  `created_at`  DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `read_at`     DATETIME        NULL,
  KEY `idx_receiver_status` (`receiver_id`, `status`),
  KEY `idx_sender` (`sender_id`),
  KEY `idx_type_status` (`type`, `status`),
  KEY `idx_parent` (`parent_id`),
  CONSTRAINT `fk_messages_sender` FOREIGN KEY (`sender_id`) REFERENCES `users`(`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_messages_receiver` FOREIGN KEY (`receiver_id`) REFERENCES `users`(`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `developer_applications` (
  `id`            BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `user_id`       BIGINT UNSIGNED NOT NULL,
  `reason`        TEXT            NOT NULL,
  `experience`    TEXT            NULL,
  `status`        ENUM('pending','approved','rejected') NOT NULL DEFAULT 'pending',
  `reject_reason` TEXT            NULL,
  `reviewed_by`   BIGINT UNSIGNED NULL,
  `reviewed_at`   DATETIME        NULL,
  `created_at`    DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at`    DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  KEY `idx_user_status` (`user_id`, `status`),
  KEY `idx_status` (`status`),
  CONSTRAINT `fk_dev_apps_user` FOREIGN KEY (`user_id`) REFERENCES `users`(`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_dev_apps_reviewer` FOREIGN KEY (`reviewed_by`) REFERENCES `users`(`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
