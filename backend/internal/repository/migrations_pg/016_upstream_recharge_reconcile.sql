-- 上游充值记账 + 余额对账。
--
-- 对账口径：I = 余额 + 上游累计消耗（同一次同步采到的两个上游自报值）。
-- 消费与失败退款不改变 I；只有入账（充值/兑换/赠送）让 I 上涨。
-- 因此 I 下降 = 使用记录之外的扣款，I 上涨 = 入账事件（拿去匹配登记的充值）。

-- 人工登记的上游充值。金额：paid_cny 实付人民币；credited_expected 上游承诺到账额度（上游计价单位）。
-- alerted_at：「到账不足 / 未到账」告警锁存，同一笔只推一次。
CREATE TABLE IF NOT EXISTS upstream_recharges (
  id                BIGSERIAL PRIMARY KEY,
  provider_id       BIGINT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
  paid_cny          DOUBLE PRECISION NOT NULL,
  credited_expected DOUBLE PRECISION NOT NULL,
  occurred_at       TIMESTAMPTZ NOT NULL,
  note              TEXT NOT NULL DEFAULT '',
  operator          TEXT NOT NULL DEFAULT '',
  alerted_at        TIMESTAMPTZ NULL,
  created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_upstream_recharges_provider ON upstream_recharges(provider_id, occurred_at);

-- 从快照序列检测出的余额异动。
-- kind：credit 入账 / deduction 不明扣减 / stats_reset 上游累计消耗回退（统计被清，提示性）。
-- 事件自带前后数值，不依赖 balance_snapshots（快照按保留期清理）；to_snapshot_id 只做幂等键，不建外键。
-- 幂等键不含 kind：类型判定依赖容差，改容差后重算同一台阶不能再落第二条。
CREATE TABLE IF NOT EXISTS upstream_balance_events (
  id              BIGSERIAL PRIMARY KEY,
  provider_id     BIGINT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
  kind            TEXT NOT NULL,
  amount          DOUBLE PRECISION NOT NULL,
  balance_before  DOUBLE PRECISION NOT NULL,
  balance_after   DOUBLE PRECISION NOT NULL,
  consumed_before DOUBLE PRECISION NOT NULL,
  consumed_after  DOUBLE PRECISION NOT NULL,
  from_at         TIMESTAMPTZ NOT NULL,
  to_at           TIMESTAMPTZ NOT NULL,
  to_snapshot_id  BIGINT NOT NULL,
  status          TEXT NOT NULL DEFAULT 'open',
  note            TEXT NOT NULL DEFAULT '',
  notified_at     TIMESTAMPTZ NULL,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (provider_id, to_snapshot_id)
);
CREATE INDEX IF NOT EXISTS idx_upstream_balance_events_provider ON upstream_balance_events(provider_id, to_at);
