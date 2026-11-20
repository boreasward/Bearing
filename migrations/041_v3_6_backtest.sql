-- 041: v3.6 历史回测的存储（spec §5.1、§5.7）。可重跑：全是 CREATE ... IF NOT EXISTS。
-- 只新增三张表和它们的索引，不改任何已有的表、行或约束；回测的日线放在自己的表里，不写 price_bars。

-- ---------------------------------------------------------------- 回测日线
-- 每次补数据对一只股票整段重取、整段替换，所以表里每只股票始终是取数那一刻的同一口径。
CREATE TABLE IF NOT EXISTS v3_backtest_bars (
  ticker     TEXT NOT NULL,
  price_date DATE NOT NULL,
  open       NUMERIC NOT NULL,
  high       NUMERIC NOT NULL,
  low        NUMERIC NOT NULL,
  close      NUMERIC NOT NULL,
  adj_close  NUMERIC NOT NULL,
  volume     BIGINT NOT NULL CHECK (volume >= 0),
  fetched_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (ticker, price_date)
);

-- ---------------------------------------------------------------- 运行
-- params：当时的信号参数与成本参数；summary：{"cells", "controls", "tables"}；
-- report：股票池的 as_of 与只数、取数失败的股票、各类计数。只有 status = 'done' 的最近一次对外可见。
CREATE TABLE IF NOT EXISTS v3_backtest_runs (
  id          BIGSERIAL PRIMARY KEY,
  status      TEXT NOT NULL CHECK (status IN ('running', 'done', 'failed')),
  params      JSONB NOT NULL,
  summary     JSONB,
  report      JSONB,
  through     DATE,
  started_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at TIMESTAMPTZ
);

-- ---------------------------------------------------------------- 每一笔交易（含对照）
CREATE TABLE IF NOT EXISTS v3_backtest_trades (
  id            BIGSERIAL PRIMARY KEY,
  run_id        BIGINT NOT NULL REFERENCES v3_backtest_runs (id),
  ticker        TEXT NOT NULL,
  session       DATE NOT NULL,
  control       BOOLEAN NOT NULL DEFAULT FALSE,
  kinds         TEXT[] NOT NULL DEFAULT '{}',
  close         NUMERIC NOT NULL,
  atr           NUMERIC,
  levels        JSONB,
  status        TEXT NOT NULL CHECK (status IN ('exited', 'unfinished', 'not_filled', 'skipped')),
  reason        TEXT,
  fill_session  DATE,
  fill_price    NUMERIC,
  sells         JSONB NOT NULL DEFAULT '[]'::jsonb,
  exit_session  DATE,
  exit_reason   TEXT,
  sessions_held INTEGER,
  stage         SMALLINT CHECK (stage IS NULL OR stage BETWEEN 0 AND 3),
  r_gross       NUMERIC,
  r_net         NUMERIC,
  ret5          NUMERIC,
  ret10         NUMERIC,
  ret20         NUMERIC,
  regime        TEXT,
  industry      TEXT,
  industry_tier TEXT,
  atr_pct       NUMERIC,
  off_high      NUMERIC,
  trend         TEXT
);
CREATE INDEX IF NOT EXISTS idx_v3_backtest_trades_run_ticker_session
  ON v3_backtest_trades (run_id, ticker, session);
