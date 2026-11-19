-- 039: 撤销 A 股（v3.3.2，docs/specs/2026-11-19-a-share-removal-design.md §5.2）。可重跑。
-- 删除 schema cn；撤掉 038 给美股表加的两张表、三个列，四条约束恢复到 038 之前的定义。
-- 保护：美股表若已经用到 038 才有的东西，报错中止，整个迁移不生效。A 股那套表有数据是预期的，不拦。

DO $$
DECLARE n bigint;
BEGIN
  IF to_regclass('announcements') IS NOT NULL THEN
    EXECUTE 'SELECT count(*) FROM announcements' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：announcements 有 % 行', n; END IF;
  END IF;
  IF to_regclass('suspensions') IS NOT NULL THEN
    EXECUTE 'SELECT count(*) FROM suspensions' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：suspensions 有 % 行', n; END IF;
  END IF;
  IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
             AND table_name = 'price_bars' AND column_name = 'prev_close') THEN
    EXECUTE 'SELECT count(*) FROM price_bars WHERE prev_close IS NOT NULL' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：price_bars.prev_close 有 % 行非空', n; END IF;
  END IF;
  IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
             AND table_name = 'price_bars' AND column_name = 'cash_dividend') THEN
    EXECUTE 'SELECT count(*) FROM price_bars WHERE cash_dividend IS NOT NULL' INTO n;
    IF n > 0 THEN RAISE EXCEPTION '039 中止：price_bars.cash_dividend 有 % 行非空', n; END IF;
  END IF;
  SELECT count(*) INTO n FROM price_bars WHERE source NOT IN ('yfinance', 'stooq');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：price_bars 有 % 行的来源是 038 才允许的值', n; END IF;
  SELECT count(*) INTO n FROM news_items WHERE source NOT IN ('yfinance', 'sec_8k');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：news_items 有 % 行的来源是 038 才允许的值', n; END IF;
  SELECT count(*) INTO n FROM earnings_dates WHERE source NOT IN ('yfinance', 'nasdaq');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：earnings_dates 有 % 行的来源是 038 才允许的值', n; END IF;
  SELECT count(*) INTO n FROM data_fetch_runs WHERE family NOT IN
    ('bars', 'news', 'sec_filings', 'fred', 'universe', 'earnings', 'fundamentals', 'sec_text', 'sector');
  IF n > 0 THEN RAISE EXCEPTION '039 中止：data_fetch_runs 有 % 行的数据族是 038 才允许的值', n; END IF;
END $$;

-- ---------------------------------------------------------------- 来源与数据族约束恢复到 038 之前
-- 沿用 031 / 038 的写法：按定义找出旧约束 DROP，再 DROP IF EXISTS 具名后 ADD。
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
  CHECK (source IN ('yfinance', 'stooq'));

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
  CHECK (source IN ('yfinance', 'sec_8k'));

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
  CHECK (source IN ('yfinance', 'nasdaq'));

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
  CHECK (family IN ('bars', 'news', 'sec_filings', 'fred', 'universe', 'earnings', 'fundamentals', 'sec_text', 'sector'));

-- ---------------------------------------------------------------- 删除 038 加的表、列与 schema cn
DROP TABLE IF EXISTS announcements;
DROP TABLE IF EXISTS suspensions;
ALTER TABLE price_bars DROP COLUMN IF EXISTS prev_close, DROP COLUMN IF EXISTS cash_dividend;
ALTER TABLE v3_plans DROP COLUMN IF EXISTS confirmed_stop_quantity;
DROP SCHEMA IF EXISTS cn CASCADE;
