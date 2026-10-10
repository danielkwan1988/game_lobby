-- 004_records.sql — 战绩
-- 与设计文档的差异（均为修正）：
--   1. 战绩由服务端中继写入，客户端无权 POST；新增 verified / disputed 标记支持双端交叉校验
--   2. 游客不写战绩（注意事项 10），因此 account_id 非空即为唯一有效来源；
--      仍保留 session_id 仅用于审计一局对战的参与者构成，不参与统计
--   3. winner_id 改为可空的 winner_seat + winner_name，避免把座位号误当用户 ID

CREATE TABLE IF NOT EXISTS `game_records` (
  `id`               BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `account_id`       BIGINT UNSIGNED NOT NULL,
  `game_id`          VARCHAR(64)     NOT NULL,
  `game_version`     VARCHAR(32)     NOT NULL DEFAULT '',
  `room_id`          VARCHAR(64)     NULL,
  `match_id`         VARCHAR(64)     NOT NULL,
  `mode`             VARCHAR(50)     NOT NULL DEFAULT 'standard',
  `result_json`      JSON            NOT NULL,
  `result_text`      TEXT            NULL,
  `outcome`          ENUM('win','loss','draw','unknown') NOT NULL DEFAULT 'unknown',
  `winner_seat`      INT             NULL,
  `winner_name`      VARCHAR(50)     NOT NULL DEFAULT '',
  `player_seat`      INT             NOT NULL DEFAULT 0,
  `player_score`     INT             NULL,
  `player_rank`      INT             NULL,
  `duration_seconds` INT UNSIGNED    NOT NULL DEFAULT 0,
  `turn_count`       INT UNSIGNED    NOT NULL DEFAULT 0,
  `verified`         TINYINT(1)      NOT NULL DEFAULT 0,
  `disputed`         TINYINT(1)      NOT NULL DEFAULT 0,
  `created_at`       DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY `uk_match_account` (`match_id`, `account_id`),
  KEY `idx_account_game` (`account_id`, `game_id`),
  KEY `idx_game` (`game_id`),
  KEY `idx_room` (`room_id`),
  KEY `idx_created` (`created_at`),
  CONSTRAINT `fk_records_account` FOREIGN KEY (`account_id`) REFERENCES `users`(`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_records_game` FOREIGN KEY (`game_id`) REFERENCES `games`(`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `match_reports` (
  `id`           BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `match_id`     VARCHAR(64)  NOT NULL,
  `room_id`      VARCHAR(64)  NULL,
  `game_id`      VARCHAR(64)  NOT NULL,
  `reporter_key` VARCHAR(80)  NOT NULL,
  `seat_index`   INT          NOT NULL DEFAULT 0,
  `result_hash`  VARCHAR(64)  NOT NULL,
  `result_json`  JSON         NOT NULL,
  `created_at`   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY `uk_match_reporter` (`match_id`, `reporter_key`),
  KEY `idx_match` (`match_id`),
  CONSTRAINT `fk_reports_game` FOREIGN KEY (`game_id`) REFERENCES `games`(`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
