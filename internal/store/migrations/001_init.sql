-- 001_init.sql — 基础账号体系
-- 与设计文档的差异（均为修正）：
--   1. users.email 允许 NULL（微信注册用户没有邮箱），唯一索引对 NULL 不生效正好满足需求
--   2. 敏感配置（微信 secret / SMTP 口令）不再落 system_config，只走 yaml/env
--   3. guest_sessions 不设外键，游客与 users 表无关联

CREATE TABLE IF NOT EXISTS `users` (
  `id`                     BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `username`               VARCHAR(50)     NOT NULL,
  `email`                  VARCHAR(190)    NULL,
  `password_hash`          VARCHAR(255)    NOT NULL DEFAULT '',
  `nickname`               VARCHAR(50)     NOT NULL DEFAULT '',
  `avatar_url`             VARCHAR(500)    NOT NULL DEFAULT '',
  `wechat_openid`          VARCHAR(64)     NULL,
  `wechat_unionid`         VARCHAR(64)     NULL,
  `wechat_nickname`        VARCHAR(50)     NOT NULL DEFAULT '',
  `wechat_avatar`          VARCHAR(500)    NOT NULL DEFAULT '',
  `phone`                  VARCHAR(20)     NULL,
  `role`                   ENUM('user','admin','super_admin') NOT NULL DEFAULT 'user',
  `status`                 ENUM('active','banned','deleted')  NOT NULL DEFAULT 'active',
  `is_developer`           TINYINT(1)      NOT NULL DEFAULT 0,
  `developer_since`        DATETIME        NULL,
  `developer_apply_status` ENUM('none','pending','approved','rejected') NOT NULL DEFAULT 'none',
  `last_login`             DATETIME        NULL,
  `created_at`             DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at`             DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  UNIQUE KEY `uk_username` (`username`),
  UNIQUE KEY `uk_email` (`email`),
  UNIQUE KEY `uk_wechat_openid` (`wechat_openid`),
  KEY `idx_role_status` (`role`, `status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `user_wechat` (
  `id`         BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `user_id`    BIGINT UNSIGNED NOT NULL,
  `openid`     VARCHAR(64)     NOT NULL,
  `unionid`    VARCHAR(64)     NULL,
  `nickname`   VARCHAR(50)     NOT NULL DEFAULT '',
  `avatar_url` VARCHAR(500)    NOT NULL DEFAULT '',
  `bound_at`   DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY `uk_openid` (`openid`),
  KEY `idx_user` (`user_id`),
  CONSTRAINT `fk_user_wechat_user` FOREIGN KEY (`user_id`) REFERENCES `users`(`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `guest_sessions` (
  `session_id` VARCHAR(64)  NOT NULL PRIMARY KEY,
  `nickname`   VARCHAR(50)  NOT NULL DEFAULT '游客',
  `avatar_url` VARCHAR(500) NOT NULL DEFAULT '/avatars/guest.png',
  `created_at` DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `last_seen`  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `expires_at` DATETIME     NOT NULL,
  KEY `idx_expires` (`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `system_config` (
  `config_key`  VARCHAR(100) NOT NULL PRIMARY KEY,
  `value`       VARCHAR(500) NOT NULL,
  `description` VARCHAR(500) NOT NULL DEFAULT '',
  `updated_at`  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT INTO `system_config` (`config_key`, `value`, `description`) VALUES
  ('room_idle_timeout_hours', '24',  '房间空闲超时时间（小时）'),
  ('max_rooms_per_user',      '10',  '每个用户最大同时房间数'),
  ('max_players_per_room',    '8',   '房间最大玩家数'),
  ('game_package_max_size_mb','200', '游戏包最大大小（MB）'),
  ('announcement',            '',    '大厅公告')
ON DUPLICATE KEY UPDATE `description` = VALUES(`description`);
