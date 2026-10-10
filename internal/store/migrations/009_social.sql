ALTER TABLE `messages` ADD COLUMN `category` VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE `messages` ADD COLUMN `metadata` TEXT NULL;
ALTER TABLE `messages` ADD COLUMN `reference_id` VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE `messages` ADD COLUMN `action_status` VARCHAR(24) NOT NULL DEFAULT '';
UPDATE messages SET category = CASE WHEN subject = '好友申请' THEN 'friend_request' WHEN subject = '好友私信' THEN 'friend_message' ELSE type END;
UPDATE messages SET reference_id = COALESCE((SELECT CAST(f.id AS CHAR) FROM friendships f WHERE f.requester_id = messages.sender_id AND f.addressee_id = messages.receiver_id LIMIT 1), '') WHERE category = 'friend_request';
UPDATE messages SET action_status = COALESCE((SELECT f.status FROM friendships f WHERE f.requester_id = messages.sender_id AND f.addressee_id = messages.receiver_id LIMIT 1), 'expired') WHERE category = 'friend_request';

CREATE TABLE IF NOT EXISTS `friend_notes` (
 `owner_id` BIGINT UNSIGNED NOT NULL,
 `friend_id` BIGINT UNSIGNED NOT NULL,
 `remark` VARCHAR(80) NOT NULL DEFAULT '',
 PRIMARY KEY (`owner_id`,`friend_id`),
 CONSTRAINT `fk_note_owner` FOREIGN KEY (`owner_id`) REFERENCES `users` (`id`) ON DELETE CASCADE,
 CONSTRAINT `fk_note_friend` FOREIGN KEY (`friend_id`) REFERENCES `users` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `room_invitations` (
 `id` VARCHAR(64) NOT NULL PRIMARY KEY,
 `room_id` VARCHAR(64) NOT NULL,
 `sender_id` BIGINT UNSIGNED NOT NULL,
 `receiver_id` BIGINT UNSIGNED NOT NULL,
 `match_seq` INT NOT NULL,
 `status` VARCHAR(24) NOT NULL DEFAULT 'pending',
 `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 CONSTRAINT `fk_invite_room` FOREIGN KEY (`room_id`) REFERENCES `rooms` (`id`) ON DELETE CASCADE,
 CONSTRAINT `fk_invite_sender` FOREIGN KEY (`sender_id`) REFERENCES `users` (`id`) ON DELETE CASCADE,
 CONSTRAINT `fk_invite_receiver` FOREIGN KEY (`receiver_id`) REFERENCES `users` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
