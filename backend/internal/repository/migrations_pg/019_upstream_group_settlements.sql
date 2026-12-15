-- 上游分组结算倍率：跑付结算场景下上游后台分组倍率多为 1:1，实际花费按此倍率叠乘。
-- 无记录或值为 1 表示无额外倍率。
CREATE TABLE IF NOT EXISTS upstream_group_settlements (
  provider_id     BIGINT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
  group_name      TEXT NOT NULL,
  settlement_rate DOUBLE PRECISION NOT NULL DEFAULT 1,
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (provider_id, group_name)
);
