-- 007_friends.sql — 好友关系
-- 房间内点击玩家可申请好友；双向确认后成为好友，好友之间可发站内私信。
-- 游客不进 users 表，天然不能被添加；加好友与私信都要求注册账号。

CREATE TABLE IF NOT EXISTS `friendships` (
  `id`           BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `requester_id` BIGINT UNSIGNED NOT NULL,
  `addressee_id` BIGINT UNSIGNED NOT NULL,
  `status`       ENUM('pending','accepted','declined') NOT NULL DEFAULT 'pending',
  `created_at`   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `responded_at` DATETIME NULL,
  UNIQUE KEY `uk_friend_pair` (`requester_id`, `addressee_id`),
  KEY `idx_friend_addressee` (`addressee_id`, `status`),
  KEY `idx_friend_requester` (`requester_id`, `status`),
  CONSTRAINT `fk_friend_requester` FOREIGN KEY (`requester_id`) REFERENCES `users`(`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_friend_addressee` FOREIGN KEY (`addressee_id`) REFERENCES `users`(`id`) ON DELETE CASCADE,
  CONSTRAINT `chk_friend_not_self` CHECK (`requester_id` <> `addressee_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
