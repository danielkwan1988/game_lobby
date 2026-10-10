-- 002_games.sql — 游戏与版本
-- 与设计文档的差异（均为修正）：
--   1. binary_url 改为 package_path / entry：游戏包是前端静态包（zip 解包目录），不是可执行文件
--   2. games.owner_id 允许 NULL 并采用 ON DELETE SET NULL，避免删除上传者时连带删除已上架游戏
--   3. manifest 使用 JSON 类型并要求非空，版本目录不可变（package_path 唯一）

--   4. name 不再是唯一键：gameId 才是唯一标识，展示名允许重复（两款不同游戏可以同名）
--      原设计的 UNIQUE(name) 会让第二款同名游戏无法上传

CREATE TABLE IF NOT EXISTS `games` (
  `id`            VARCHAR(64)     NOT NULL PRIMARY KEY,
  `name`          VARCHAR(100)    NOT NULL,
  `name_en`       VARCHAR(100)    NOT NULL DEFAULT '',
  `description`   TEXT            NULL,
  `description_en` TEXT           NULL,
  `category`      VARCHAR(50)     NOT NULL DEFAULT 'board',
  `status`        ENUM('draft','published','unpublished','maintenance','deprecated') NOT NULL DEFAULT 'draft',
  `owner_id`      BIGINT UNSIGNED NULL,
  `icon_path`     VARCHAR(500)    NOT NULL DEFAULT '',
  `current_version` VARCHAR(32)   NULL,
  `min_players`   INT UNSIGNED    NOT NULL DEFAULT 2,
  `max_players`   INT UNSIGNED    NOT NULL DEFAULT 4,
  `play_count`    INT UNSIGNED    NOT NULL DEFAULT 0,
  `tags`          JSON            NULL,
  `created_at`    DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at`    DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `published_at`  DATETIME        NULL,
  KEY `idx_status` (`status`),
  KEY `idx_category` (`category`),
  KEY `idx_owner` (`owner_id`),
  CONSTRAINT `fk_games_owner` FOREIGN KEY (`owner_id`) REFERENCES `users`(`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `game_versions` (
  `id`           BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `game_id`      VARCHAR(64)     NOT NULL,
  `version`      VARCHAR(32)     NOT NULL,
  `package_path` VARCHAR(500)    NOT NULL,
  `entry`        VARCHAR(200)    NOT NULL DEFAULT 'index.html',
  `manifest`     JSON            NOT NULL,
  `changelog`    TEXT            NULL,
  `status`       ENUM('current','previous','archived') NOT NULL DEFAULT 'previous',
  `file_size`    BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `file_hash`    VARCHAR(64)     NOT NULL DEFAULT '',
  `uploaded_by`  BIGINT UNSIGNED NULL,
  `created_at`   DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY `uk_game_version` (`game_id`, `version`),
  KEY `idx_game_status` (`game_id`, `status`),
  CONSTRAINT `fk_versions_game` FOREIGN KEY (`game_id`) REFERENCES `games`(`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_versions_uploader` FOREIGN KEY (`uploaded_by`) REFERENCES `users`(`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `game_configs` (
  `id`           BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `game_id`      VARCHAR(64)  NOT NULL,
  `config_key`   VARCHAR(100) NOT NULL,
  `config_value` JSON         NOT NULL,
  `description`  VARCHAR(500) NOT NULL DEFAULT '',
  `created_at`   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY `uk_game_key` (`game_id`, `config_key`),
  CONSTRAINT `fk_game_configs_game` FOREIGN KEY (`game_id`) REFERENCES `games`(`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
