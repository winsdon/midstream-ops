-- Record last sync duration (ms) for upstream provider cards.
ALTER TABLE collector_state
  ADD COLUMN IF NOT EXISTS last_duration_ms BIGINT;
