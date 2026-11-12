-- 038: v3.4 A 股的数据来源、公告表、停牌表、日线附加列、条件单已确认数量（spec §9–§11）。可重跑。
-- 对美股与 A 股两套表各执行一遍；只放宽约束、加列、建表，不改写任何已有行。
-- 只追加：announcements、suspensions。

-- ---------------------------------------------------------------- 放宽来源与数据族约束
-- 沿用 031 的写法：按定义找出旧约束 DROP，再 DROP IF EXISTS 具名后 ADD。
DO $$
DECLARE cname text;
BEGIN
  FOR cname IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'price_bars'::regclass AND contype = 'c'
      AND pg_get_constraintdef(oid) ~ '\msource\M'
  LOOP EXECUTE format('ALTER TABLE price_bars DROP CONSTRAINT %I', cname); END LOOP;
END $$;
ALTER TABLE price_bars DROP CONSTRAINT IF EXISTS price_bars_source_check;
ALTER TABLE price_bars ADD CONSTRAINT price_bars_source_check
  CHECK (source IN ('yfinance', 'stooq', 'tencent', 'baostock', 'csindex'));

DO $$
DECLARE cname text;
BEGIN
  FOR cname IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'news_items'::regclass AND contype = 'c'
      AND pg_get_constraintdef(oid) ~ '\msource\M'
  LOOP EXECUTE format('ALTER TABLE news_items DROP CONSTRAINT %I', cname); END LOOP;
END $$;
ALTER TABLE news_items DROP CONSTRAINT IF EXISTS news_items_source_check;
ALTER TABLE news_items ADD CONSTRAINT news_items_source_check
  CHECK (source IN ('yfinance', 'sec_8k', 'eastmoney'));

DO $$
DECLARE cname text;
BEGIN
  FOR cname IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'earnings_dates'::regclass AND contype = 'c'
      AND pg_get_constraintdef(oid) ~ '\msource\M'
  LOOP EXECUTE format('ALTER TABLE earnings_dates DROP CONSTRAINT %I', cname); END LOOP;
END $$;
ALTER TABLE earnings_dates DROP CONSTRAINT IF EXISTS earnings_dates_source_check;
ALTER TABLE earnings_dates ADD CONSTRAINT earnings_dates_source_check
  CHECK (source IN ('yfinance', 'nasdaq', 'eastmoney', 'cninfo'));

DO $$
DECLARE cname text;
BEGIN
  FOR cname IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'data_fetch_runs'::regclass AND contype = 'c'
      AND pg_get_constraintdef(oid) ~ '\mfamily\M'
  LOOP EXECUTE format('ALTER TABLE data_fetch_runs DROP CONSTRAINT %I', cname); END LOOP;
END $$;
ALTER TABLE data_fetch_runs DROP CONSTRAINT IF EXISTS data_fetch_runs_family_check;
ALTER TABLE data_fetch_runs ADD CONSTRAINT data_fetch_runs_family_check
  CHECK (family IN ('bars', 'news', 'sec_filings', 'fred', 'universe', 'earnings', 'fundamentals', 'sec_text', 'sector',
                    'announcements', 'macro'));

-- ---------------------------------------------------------------- 日线附加列（前收盘价、每股现金分红），都可空
ALTER TABLE price_bars
  ADD COLUMN IF NOT EXISTS prev_close NUMERIC(18,6),
  ADD COLUMN IF NOT EXISTS cash_dividend NUMERIC(18,6);

-- ---------------------------------------------------------------- 公告与停牌（只追加）
CREATE TABLE IF NOT EXISTS announcements (
  id           BIGSERIAL PRIMARY KEY,
  ticker       TEXT NOT NULL,
  ann_key      TEXT NOT NULL,
  title        TEXT NOT NULL,
  category     TEXT,
  announced_on DATE NOT NULL,
  url          TEXT,
  source       TEXT NOT NULL CHECK (source IN ('cninfo', 'eastmoney')),
  fetched_at   TIMESTAMPTZ NOT NULL,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (source, ann_key)
);
CREATE INDEX IF NOT EXISTS idx_announcements_ticker ON announcements (ticker, announced_on DESC);

CREATE TABLE IF NOT EXISTS suspensions (
  id         BIGSERIAL PRIMARY KEY,
  ticker     TEXT NOT NULL,
  price_date DATE NOT NULL,
  source     TEXT NOT NULL CHECK (source IN ('baostock', 'eastmoney')),
  fetched_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (ticker, price_date)
);

-- ---------------------------------------------------------------- 条件单已确认的数量（可空）
ALTER TABLE v3_plans ADD COLUMN IF NOT EXISTS confirmed_stop_quantity NUMERIC(18,6);
