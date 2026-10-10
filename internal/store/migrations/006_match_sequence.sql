-- 006_match_sequence.sql — 对局序号
-- 为什么需要：matchID 原本用 started_at 时间戳生成，但 MySQL DATETIME 只精确到秒，
-- 房主快速「重开一局」会落在同一秒，导致两局的 matchID 相同，第二局战绩被
-- game_records 的 uk_match_account 唯一键当作重复而静默丢弃。
-- 改为房间自持的递增序号，与时间精度无关，且房主与客人上报时取到同一个值，
-- 交叉校验仍然成立。

ALTER TABLE `rooms` ADD COLUMN `match_seq` INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已开始的对局次数';
