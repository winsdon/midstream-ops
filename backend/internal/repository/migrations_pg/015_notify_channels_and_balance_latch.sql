-- 对象级通知渠道 + 上游余额告警锁存。
--
-- notify_channels：JSON 数组（如 ["feishu","email"]）。上游默认飞书（存量也回填飞书）；
--   授信客户默认空数组 = 跟随全局设置。清空 = 跟随全局。
-- balance_alert_at：上次发出余额告警的时刻；NULL = 当前不在告警态。
--   落库而不是放内存：进程重启后不再立刻重发同一条告警。
ALTER TABLE providers
  ADD COLUMN IF NOT EXISTS notify_channels TEXT NOT NULL DEFAULT '["feishu"]';
ALTER TABLE providers
  ADD COLUMN IF NOT EXISTS balance_alert_at TIMESTAMPTZ NULL;
ALTER TABLE customers
  ADD COLUMN IF NOT EXISTS notify_channels TEXT NOT NULL DEFAULT '[]';
