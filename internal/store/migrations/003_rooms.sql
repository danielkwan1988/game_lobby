-- 003_rooms.sql — 房间与席位
-- 与设计文档的差异（均为修正）：
--   1. 补上 owner_session_id：文档 §7.2.5 的游客房主逻辑依赖它，但建表语句里没有该列
--   2. room_players 唯一键改为 (room_id, occupant_key)：文档用 (room_id,user_id,session_id)，
--      而 MySQL 唯一索引不约束 NULL，游客与注册用户都能重复入座，防重完全失效。
--      occupant_key 由应用层生成：注册用户 "u:{id}"，游客 "g:{session_id}"，必然非空。
--   3. 席位唯一约束 (room_id, seat_index) 独立成键，防止两人抢占同一席位
--   4. password 字段存 bcrypt 哈希，不存明文

CREATE TABLE IF NOT EXISTS `rooms` (
  `id`               VARCHAR(64)     NOT NULL PRIMARY KEY,
  `code`             VARCHAR(12)     NOT NULL,
  `game_id`          VARCHAR(64)     NOT NULL,
  `game_version`     VARCHAR(32)     NOT NULL,
  `name`             VARCHAR(100)    NOT NULL DEFAULT '',
  `owner_id`         BIGINT UNSIGNED NULL,
  `owner_session_id` VARCHAR(64)     NULL,
  `owner_name`       VARCHAR(50)     NOT NULL DEFAULT '',
  `owner_is_guest`   TINYINT(1)      NOT NULL DEFAULT 0,
  `status`           ENUM('waiting','playing','finished','destroyed') NOT NULL DEFAULT 'waiting',
  `mode`             VARCHAR(50)     NOT NULL DEFAULT 'standard',
  `password_hash`    VARCHAR(255)    NULL,
  `max_players`      INT UNSIGNED    NOT NULL DEFAULT 2,
  `current_players`  INT UNSIGNED    NOT NULL DEFAULT 0,
  `config`           JSON            NULL,
  `started_at`       DATETIME        NULL,
  `finished_at`      DATETIME        NULL,
  `destroyed_at`     DATETIME        NULL,
  `destroy_reason`   VARCHAR(50)     NULL,
  `created_at`       DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at`       DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `expires_at`       DATETIME        NULL,
  UNIQUE KEY `uk_code_live` (`code`, `status`),
  KEY `idx_game_status` (`game_id`, `status`),
  KEY `idx_owner` (`owner_id`),
  KEY `idx_owner_session` (`owner_session_id`),
  KEY `idx_expires` (`expires_at`),
  KEY `idx_status_updated` (`status`, `updated_at`),
  CONSTRAINT `fk_rooms_game` FOREIGN KEY (`game_id`) REFERENCES `games`(`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_rooms_owner` FOREIGN KEY (`owner_id`) REFERENCES `users`(`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `room_players` (
  `id`            BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `room_id`       VARCHAR(64)     NOT NULL,
  `occupant_key`  VARCHAR(80)     NOT NULL,
  `user_id`       BIGINT UNSIGNED NULL,
  `session_id`    VARCHAR(64)     NULL,
  `seat_index`    INT             NOT NULL DEFAULT 0,
  `player_name`   VARCHAR(50)     NOT NULL,
  `avatar_url`    VARCHAR(500)    NOT NULL DEFAULT '',
  `team`          VARCHAR(20)     NULL,
  `is_guest`      TINYINT(1)      NOT NULL DEFAULT 0,
  `is_spectator`  TINYINT(1)      NOT NULL DEFAULT 0,
  `status`        ENUM('waiting','ready','playing','disconnected','left') NOT NULL DEFAULT 'waiting',
  `joined_at`     DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `left_at`       DATETIME        NULL,
  UNIQUE KEY `uk_room_occupant` (`room_id`, `occupant_key`),
  UNIQUE KEY `uk_room_seat` (`room_id`, `seat_index`),
  KEY `idx_user` (`user_id`),
  KEY `idx_session` (`session_id`),
  CONSTRAINT `fk_room_players_room` FOREIGN KEY (`room_id`) REFERENCES `rooms`(`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_room_players_user` FOREIGN KEY (`user_id`) REFERENCES `users`(`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
