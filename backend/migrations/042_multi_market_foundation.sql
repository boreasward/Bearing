-- 042: 多市场（美股 / A 股 / 港股）日频数据底座（docs/specs/2026-12-13-multi-market-data-foundation-design.md §5.3）。
-- 幂等可重跑：新增 md_securities、md_daily_bars、md_corporate_actions，并最小放宽 price_bars / data_fetch_runs 约束。

CREATE TABLE IF NOT EXISTS md_securities (
  security_id    TEXT PRIMARY KEY,
  market         TEXT NOT NULL CHECK (market IN ('US', 'CN', 'HK')),
  asset_type     TEXT NOT NULL CHECK (asset_type IN ('stock', 'index')),
  code           TEXT NOT NULL,
  exchange       TEXT NOT NULL,
  name_zh        TEXT,
  name_en        TEXT,
  currency       TEXT NOT NULL CHECK (currency IN ('USD', 'CNY', 'HKD')),
  lot_size       INTEGER CHECK (lot_size IS NULL OR lot_size > 0),
  status         TEXT NOT NULL DEFAULT 'unknown' CHECK (status IN ('active', 'delisted', 'halted', 'unknown')),
  listed_date    DATE,
  delisted_date  DATE,
  vendor_symbols JSONB NOT NULL DEFAULT '{}',
  initial_start  DATE,
  initial_end    DATE,
  initial_status TEXT NOT NULL DEFAULT 'pending' CHECK (initial_status IN ('pending', 'partial', 'complete')),
  initial_gaps   JSONB NOT NULL DEFAULT '[]',
  source         TEXT NOT NULL,
  fetched_at     TIMESTAMPTZ NOT NULL,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (market, asset_type, code)
);

CREATE TABLE IF NOT EXISTS md_daily_bars (
  id          BIGSERIAL PRIMARY KEY,
  security_id TEXT NOT NULL REFERENCES md_securities(security_id),
  trade_date  DATE NOT NULL,
  open        NUMERIC(20,6) NOT NULL CHECK (open > 0),
  high        NUMERIC(20,6) NOT NULL CHECK (high > 0),
  low         NUMERIC(20,6) NOT NULL CHECK (low > 0),
  close       NUMERIC(20,6) NOT NULL CHECK (close > 0),
  prev_close  NUMERIC(20,6) CHECK (prev_close IS NULL OR prev_close > 0),
  volume      BIGINT NOT NULL CHECK (volume >= 0),
  turnover    NUMERIC(24,4) CHECK (turnover IS NULL OR turnover >= 0),
  revision    INTEGER NOT NULL CHECK (revision >= 1),
  source      TEXT NOT NULL CHECK (source IN ('yfinance', 'tiingo', 'eastmoney', 'tencent', 'csindex')),
  fetched_at  TIMESTAMPTZ NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  CHECK (low <= open AND open <= high AND low <= close AND close <= high),
  UNIQUE (security_id, trade_date, revision)
);

CREATE INDEX IF NOT EXISTS idx_md_daily_bars_lookup
  ON md_daily_bars (security_id, trade_date DESC, revision DESC);
CREATE INDEX IF NOT EXISTS idx_md_daily_bars_fetched
  ON md_daily_bars (security_id, fetched_at DESC);

CREATE TABLE IF NOT EXISTS md_corporate_actions (
  id                BIGSERIAL PRIMARY KEY,
  security_id       TEXT NOT NULL REFERENCES md_securities(security_id),
  ex_date           DATE NOT NULL,
  split_factor      NUMERIC(20,8) NOT NULL DEFAULT 1 CHECK (split_factor > 0),
  cash_dividend     NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (cash_dividend >= 0),
  dividend_currency TEXT,
  rights_ratio      NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (rights_ratio >= 0),
  rights_price      NUMERIC(20,6) CHECK (rights_price IS NULL OR rights_price >= 0),
  active            BOOLEAN NOT NULL DEFAULT true,
  raw_note          TEXT,
  revision          INTEGER NOT NULL CHECK (revision >= 1),
  source            TEXT NOT NULL CHECK (source IN ('yfinance', 'tiingo', 'eastmoney', 'tencent')),
  fetched_at        TIMESTAMPTZ NOT NULL,
  created_at        TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  CHECK (
    (cash_dividend = 0 AND (dividend_currency IS NULL OR dividend_currency IN ('USD', 'CNY', 'HKD')))
    OR (cash_dividend > 0 AND dividend_currency IS NOT NULL AND dividend_currency IN ('USD', 'CNY', 'HKD'))
  ),
  CHECK (active = false OR split_factor <> 1 OR cash_dividend > 0 OR rights_ratio > 0),
  UNIQUE (security_id, ex_date, revision)
);

CREATE INDEX IF NOT EXISTS idx_md_corporate_actions_lookup
  ON md_corporate_actions (security_id, ex_date DESC, revision DESC);

-- ---------------------------------------------------------------- 现有表的最小兼容放宽
-- price_bars：不动任何列与索引，仅增加 tiingo 作为美股日线备源。
DO $$
DECLARE cname text;
BEGIN
  FOR cname IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'price_bars'::regclass AND contype = 'c'
      AND conkey = ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid = 'price_bars'::regclass AND attname = 'source')]
      AND pg_get_expr(conbin, conrelid) IN (
        '(source = ANY (ARRAY[''yfinance''::text, ''stooq''::text]))',
        '(source = ANY (ARRAY[''yfinance''::text, ''stooq''::text, ''tiingo''::text]))'
      )
  LOOP EXECUTE format('ALTER TABLE price_bars DROP CONSTRAINT %I', cname); END LOOP;
END $$;
ALTER TABLE price_bars ADD CONSTRAINT price_bars_source_check
  CHECK (source IN ('yfinance', 'stooq', 'tiingo'));

-- data_fetch_runs：增加三个底座数据族（只动 family 约束，不误删 scope 约束）。
DO $$
DECLARE cname text;
BEGIN
  FOR cname IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'data_fetch_runs'::regclass AND contype = 'c'
      AND conkey = ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid = 'data_fetch_runs'::regclass AND attname = 'family')]
      AND pg_get_expr(conbin, conrelid) IN (
        '(family = ANY (ARRAY[''bars''::text, ''news''::text, ''sec_filings''::text, ''fred''::text, ''universe''::text, ''earnings''::text, ''fundamentals''::text, ''sec_text''::text, ''sector''::text]))',
        '(family = ANY (ARRAY[''bars''::text, ''news''::text, ''sec_filings''::text, ''fred''::text, ''universe''::text, ''earnings''::text, ''fundamentals''::text, ''sec_text''::text, ''sector''::text, ''md_securities''::text, ''md_index_bars''::text, ''md_daily_bars''::text]))'
      )
  LOOP EXECUTE format('ALTER TABLE data_fetch_runs DROP CONSTRAINT %I', cname); END LOOP;
END $$;
ALTER TABLE data_fetch_runs ADD CONSTRAINT data_fetch_runs_family_check
  CHECK (family IN (
    'bars', 'news', 'sec_filings', 'fred', 'universe',
    'earnings', 'fundamentals', 'sec_text', 'sector',
    'md_securities', 'md_index_bars', 'md_daily_bars'
  ));

-- data_fetch_runs.scope：若旧库仍保留仅限 family/ticker 的枚举约束，精确放宽到兼容 daily、screen_new_members，
-- 并完整保留 (scope = 'ticker') = (ticker IS NOT NULL) 联动检查。
DO $$
DECLARE
  cname text;
  found_narrow boolean := false;
BEGIN
  FOR cname IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'data_fetch_runs'::regclass AND contype = 'c'
      AND pg_get_expr(conbin, conrelid) IN (
        '(scope = ANY (ARRAY[''family''::text, ''ticker''::text]))',
        '(scope = ANY (ARRAY[''ticker''::text, ''family''::text]))'
      )
  LOOP
    found_narrow := true;
    EXECUTE format('ALTER TABLE data_fetch_runs DROP CONSTRAINT %I', cname);
  END LOOP;
  IF found_narrow THEN
    ALTER TABLE data_fetch_runs ADD CONSTRAINT data_fetch_runs_scope_check
      CHECK (scope IN ('family', 'ticker', 'daily', 'screen_new_members'));
  END IF;
END $$;
