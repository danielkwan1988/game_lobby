CREATE TABLE IF NOT EXISTS `game_runtimes` (
 `game_id` VARCHAR(64) NOT NULL,
 `version` VARCHAR(32) NOT NULL,
 `binding` LONGTEXT NOT NULL,
 `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY (`game_id`,`version`),
 CONSTRAINT `fk_runtime_game` FOREIGN KEY (`game_id`) REFERENCES `games` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
