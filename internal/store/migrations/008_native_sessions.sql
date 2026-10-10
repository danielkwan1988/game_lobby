CREATE TABLE IF NOT EXISTS `game_sessions` (
 `room_id` VARCHAR(64) NOT NULL PRIMARY KEY,
 `match_seq` INT NOT NULL,
 `engine_version` VARCHAR(32) NOT NULL,
 `snapshot` LONGTEXT NOT NULL,
 `updated_at` DATETIME NOT NULL,
 CONSTRAINT `fk_session_room` FOREIGN KEY (`room_id`) REFERENCES `rooms` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `game_actions` (
 `id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 `room_id` VARCHAR(64) NOT NULL,
 `match_seq` INT NOT NULL,
 `revision` BIGINT NOT NULL,
 `seat` INT NOT NULL,
 `action_id` VARCHAR(96) NOT NULL,
 `body` LONGTEXT NOT NULL,
 UNIQUE KEY `uk_game_revision` (`room_id`, `match_seq`, `revision`),
 CONSTRAINT `fk_action_room` FOREIGN KEY (`room_id`) REFERENCES `rooms` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
