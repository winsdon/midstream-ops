-- 对账改为「只对登记的充值」：到账核对 + 按间隔对账理论余额。
--
-- 016 的全站连续检测（upstream_balance_events）下线：上游 total_actual_cost 会随清理旧日志回退、
-- 读数存在秒级先后抖动，连续检测误报多。表内全是可重算的派生数据（acked 的均为自动确认的入账），直接删除。
DROP TABLE IF EXISTS upstream_balance_events;

-- 到账核对结果（对账任务回填；修改充值时清空重算）。
--   before_at / balance_before：到账台阶前一点；arrived_at / anchor_balance / anchor_snapshot_id：台阶后一点（起算点）。
--   credited_actual = Δ余额 + 期间消耗（上游计价单位）。
ALTER TABLE upstream_recharges
  ADD COLUMN IF NOT EXISTS before_at          TIMESTAMPTZ NULL,
  ADD COLUMN IF NOT EXISTS balance_before     DOUBLE PRECISION NULL,
  ADD COLUMN IF NOT EXISTS credited_actual    DOUBLE PRECISION NULL,
  ADD COLUMN IF NOT EXISTS arrived_at         TIMESTAMPTZ NULL,
  ADD COLUMN IF NOT EXISTS anchor_balance     DOUBLE PRECISION NULL,
  ADD COLUMN IF NOT EXISTS anchor_snapshot_id BIGINT NULL;

-- 每次对账一行：理论余额 = 起算余额 − 起算后的上游消耗；差额 = 实际 − 理论；本期变化 = 本次差额 − 上次差额。
-- status：ok / deduction（本期变化 < −容差，不明扣减）/ unrecorded_credit（> +容差，未登记入账）/ gap（数据中断，重新起算）。
-- snapshot_id 是本次取值的快照，下次从它续算；不建外键（快照按保留期清理）。
CREATE TABLE IF NOT EXISTS upstream_recharge_checks (
  id                  BIGSERIAL PRIMARY KEY,
  recharge_id         BIGINT NOT NULL REFERENCES upstream_recharges(id) ON DELETE CASCADE,
  checkpoint_at       TIMESTAMPTZ NOT NULL,
  snapshot_id         BIGINT NOT NULL,
  snapshot_at         TIMESTAMPTZ NOT NULL,
  theoretical_balance DOUBLE PRECISION NOT NULL,
  actual_balance      DOUBLE PRECISION NOT NULL,
  period_spend        DOUBLE PRECISION NOT NULL,
  diff                DOUBLE PRECISION NOT NULL,
  period_change       DOUBLE PRECISION NOT NULL,
  status              TEXT NOT NULL,
  acked               BOOLEAN NOT NULL DEFAULT FALSE,
  note                TEXT NOT NULL DEFAULT '',
  notified_at         TIMESTAMPTZ NULL,
  created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (recharge_id, checkpoint_at)
);
CREATE INDEX IF NOT EXISTS idx_upstream_recharge_checks_status ON upstream_recharge_checks(status, acked);
