# A 股数据来源（v3.4 阶段二）

A 股（`--market cn`）的每一族数据各有主源与备源。本文是它们的运维说明：每类数据取自哪里、备源缺什么、已知限制、怎么探活、年度更新休市表与申万对照表、股票池快照与简称文件在哪、怎么重建，以及上线第 3 步（R3）要对真数据逐项核对的清单。设计见 [v3.4 设计](../specs/2026-11-12-v3.4-multi-market-a-share-design.md) §7，实施见 [阶段二 plan](../plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md)。

> **状态：2026-11-13 已对真实数据源跑过 R3（见文末「R3 核对结果」）。** A 股的数据源全部是非官方接口，字段与行为随时可能变化；真实响应与夹具不符的 8 处已按真实响应改过。东方财富三大报表的科目含义与累计值拆单季的口径只核对了「取得到、能解析」，没有逐项核对数值。

## 每类数据的主源与备源

数据族按采集顺序（`data/registry.py::CN_MODULES`）；`data.registry --market cn list` 列出的就是这八族。主源失败且失败原因属于 `timeout`、`network`、`http_5xx`、`http_429`、`empty` 时切备源；**`parse`（厂商改了字段）只有在表里标「解析失败也切备源」的族才切**，其余族解析失败就是这只股票当天的失败。

| 数据 | 族 | 主源 | 备源 | 备注 |
| --- | --- | --- | --- | --- |
| 股票池（沪深 300 主板成分） | `universe` | 中证指数公司 `000300cons.xls`（读 `.xls` 用 `xlrd`） | baostock `query_hs300_stocks` | 只留主板（`600/601/603/605` 为 `.SH`，`000/001/002/003` 为 `.SZ`）；创业板、科创板、北交所丢弃并按板块计数；主板成员数不在 200–300 之间按解析失败处理；**解析失败也切备源**。结果存成快照文件，不进数据库 |
| 个股日线 | `bars` | 腾讯未复权日线 `web.ifzq.gtimg.cn/appstock/app/kline/kline`（成交量「手」×100 换成股） | baostock 未复权日线（`adjustflag=3`，成交量已是股） | 复权事件（`query_dividend_data`）与前复权收盘（`adjustflag=2`）取自 baostock，**主备都必需**：任一取不到，这只股票整体失败、不入库，原因写「复权事件取不到」。baostock 原始行另提供前收盘价与交易状态（附加信息，失败不算失败）。腾讯解析失败不切备源 |
| ETF 日线 | `bars` | 腾讯未复权日线 | baostock | 不取复权事件，`adj_close = close`；取 baostock 原始行的前收盘与交易状态 |
| 指数日线（沪深 300） | `bars` | 中证指数公司行情 `csindex.com.cn/csindex-home/perf/index-perf`，失败再用腾讯（`sh000300`） | baostock | 指数不停牌，不取前收盘 |
| 停牌 | `bars` 附带 | baostock 交易状态（`tradestatus`） | 东方财富停牌表（`RPT_CUSTOM_SUSPEND_DATA`，区间按上交所日历展开成交易日） | 只在 baostock 原始行取不到时用备源；都失败时记 `unavailable`，不拖垮日线。存进停牌表 `suspensions`（只追加） |
| 财报披露日 | `earnings` | 东方财富预约披露（`RPT_PUBLIC_BS_APPOIN`） | 巨潮预约披露（`getPrbookInfo`） | 备源只在它知道日期时才算成功（它说 unknown 不能替主源下结论）；整张表按报告期进程内缓存 1 小时，失败只记 120 秒；**解析失败也切备源** |
| 行业 | `sector` | 申万一级文件（`swsresearch.com`，`StockClassifyUse_stock.xls`）加仓库里的对照表 | baostock 证监会行业（`query_stock_industry`） | 取申万一级作分组，备源取证监会行业名；**解析失败也切备源**；下载失败在进程内记 600 秒，避免逐只重试。见下文「申万对照表」 |
| 宏观 | `macro` | 东方财富国债收益率表（`RPTA_WEB_TREASURYYIELD`） | 无 | 一条序列 `CN10Y2Y`＝10 年减 2 年（百分点，Decimal 计算）；窗口内没有同日的两端数据按失败（`empty`）；**信用利差没有数据源**，`get_market` 写 `no_source` |
| 新闻 | `news` | 东方财富搜索（JSONP） | 无 | 只取标题、媒体与时间，没有正文；上海时间转 UTC |
| 公告 | `announcements` | 巨潮 `hisAnnouncement/query` | 东方财富 `np-anotice-stock` | 只取列表：日期、标题、类别、PDF 链接，没有正文；翻页到页数上限仍有更多时按解析失败，不静默截断；**解析失败也切备源**。存进公告表 `announcements`（只追加） |
| 基本面 | `fundamentals` | 东方财富三大报表（`RPT_DMSK_FN_INCOME` / `_BALANCE` / `_CASHFLOW`），累计值拆单季 | baostock 财务指标（`query_profit_data`） | 备源只有营业收入与净利润，其余科目写「baostock 没有这一项」的空值行；备源**不覆盖**主源已存的键，主源恢复后照常覆盖备源存的行；**解析失败也切备源**；没有公告日的财报期不出行（保证只读当时已公开的数据）。数据写进 `us_research_observations`（迁移 014，两市场同名表） |
| 中文简称 | 不是族 | 沪深 300 成分文件里的名称，及腾讯行情 `qt.gtimg.cn`（GBK，每次最多 60 只）对关注列表等其余代码的补取 | 无 | 存进简称文件，见下文「快照与简称文件」；取不到只写一行警告，不影响采集 |

**与同类项目的对照**：开源项目 HKUDS/Vibe-Trading 的 A 股数据链用同样的 腾讯 → 东方财富 → baostock 顺序（按被封 IP 的风险从低到高排），它的未复权日线接口正是 `kline/kline`（`fqkline/get` 返回前复权，不能用）；请求头带桌面 Chrome 的 `User-Agent` 与 `Referer: https://web.ifzq.gtimg.cn/`，每页 500 根、往回分页。本系统的腾讯适配器照此取数。对方的链里还有 akshare 作第三备源，本系统没有接，列在 [roadmap](../roadmap.md) 的后续项里。

### 价格口径与「不拿昨天冒充今天」

- 入库日线在「当前送转口径」下连续：价格经送转调整、不经现金分红调整；另有 `adj_close`（前复权收盘）、`split_factor`（送转当天记比例）、`prev_close`（前收盘价，涨跌停价的依据）与 `cash_dividend`（除息当天每股现金分红）三列。送转之后，之前的日线以新口径的修订行整段追加（与美股拆股的采集形状一致，`execution/basis.py::bars_as_of` 原样适用）。回归样例：比亚迪 2025-07-29「10 送 8 转 12」，比例 3.0。
- 没有送转的股票重取不多写修订行；新行带了 `prev_close` / `cash_dividend` 而旧行没有时才追加一行修订。
- **数据源没给当天的日线就是没有**：腾讯行的日期限定在 `[start, 会话日]`，晚于会话日的丢弃，不改标日期；基准（沪深 300）当天没有日线时当天出错误简报，个股没有只算缺。
- baostock 的当天数据通常晚于腾讯：当天前复权收盘缺失时 `adj_close` 暂退回当天的 `close`，第二天重取会补上。

### 取数的保护

- **baostock 单线程**：整个 登录 / 查询 / 登出 由一把进程锁串行，单次调用 35 秒期限（`hard_deadline`）；超时或连接异常后丢弃登录状态、下次重新登录。**错误码以 `10002` 开头的（baostock 把网络失败包成的码，如 10002007 登录失败）按网络错误处理**，所以会重试与切备源，其余错误码按「其他」。
- **熔断**：连续 3 次网络 / 超时失败后，120 秒内对 baostock 的调用直接以网络错误失败、不碰 baostock；一次成功清零；窗口过后放一次探测，探测失败立刻再熔断。
- **复权事件取不到后备源不再问 baostock**：主源因复权失败而失败时，备源 `baostock` 对同一只股票同一个会话日直接以同样的原因失败，不再重复调用。
- HTTP 取数走现有的 fetch-1 策略（4xx 立即失败，429 / 5xx / 超时重试），同一主机两次请求之间有最小间隔（腾讯、东方财富、巨潮、中证指数公司、申万各自设了值）。

## 已知限制

- **全部是非官方接口**：没有明确授权，可能随时改字段、限流或封禁。东方财富与巨潮改字段的风险最高（它们只在解析失败时靠备源兜）。这是本版最大的风险，靠每类数据配主备源、失败当天出错误简报来兜。
- **东方财富的 K 线接口（push2his）不用**：2026-11-12 实测请求一次后连续 15 分钟以上不通，所以日线只用腾讯与 baostock；东方财富只用于财报披露日、基本面、新闻、公告、国债收益率与停牌备源。
- **复权事件没有备源**：spec 写的新浪复权接口只给后复权因子，现金分红与送转混在一起，拆不出送转比例，没有实现。baostock 取不到某只股票的复权事件时，这只股票本次不入库、当天按缺日线处理，原因写「复权事件取不到」；上线后 baostock 若不稳，再单独做备源（或加 akshare，见 roadmap）。
- **申万文件的证书链**：Python 请求 `swsresearch.com` 报证书链错误，下载用的会话只对这一个主机关闭证书校验，警告只在这次下载内静默（其他请求的校验不变）；这是权宜之计，R3 要复查。
- **信用利差没有数据源**（中债收益率网站实测不通）；新闻与宏观没有备源。
- **日历表只覆盖 2025-01-01 至 2026-12-31**，年度更新见下文。
- 腾讯日线接口的返回在真实环境里没有跑过：它的 `User-Agent`、`Referer` 与分页是照参考项目写的。

## 探活命令

只读、会联网，不写库、不进任何一次普通测试运行（默认全部跳过）：

```bash
INVESTMENT_ASSISTANT_LIVE_CN=1 .venv/bin/python -m pytest -q tests/test_cn_live.py
```

两条用例：`test_sse_2026_matches_baostock_day_by_day`（本地休市表与 baostock 的 2026 全年 365 天逐日比对，一天都不能不同）与 `test_byd_2025_07_29_split_shape`（比亚迪送转日的真实形状：腾讯原始日线 + baostock 复权事件 → 送转口径，比例 3.0、送转前后收盘相差不到一个数量级、成交量是股）。**现有的探活只覆盖日历与行情**，成分文件、申万、东方财富、巨潮、中证指数公司行情没有自动探活，用下面的 R3 清单手动核对。数据族的手动拉取（写 `data_fetch_runs`，需要库）：

```bash
.venv/bin/python -m investment_assistant.data.registry --market cn list              # 八族与各自的数据源
.venv/bin/python -m investment_assistant.data.registry --market cn fetch universe    # 手动拉一次股票池快照
.venv/bin/python -m investment_assistant.data.registry --market cn fetch bars --ticker 600089.SH
```

## 日历：每年更新休市表

A 股交易日历是 `config/calendars/sse.json`（`covered_from`、`covered_through`、`closed` 列表，周末不交易、调休上班的周六也不开市）。**覆盖范围之外的日期既不是交易日也不是休市日，抛 `CalendarNotCovered`**：每日任务写「交易日历未更新到 {年} 年」的错误简报，不会悄悄算错。覆盖结束前不足 `v3.calendar_warn_days`（30）天时，简报的「提醒」段每天写一句「交易日历只更新到 …，还剩 N 天」，**对 2026 年的表从 2026-12-02 起（剩余天数小于 30）**；过期后写「交易日历已过期」。每次采集时另把手工表与 baostock 的日历对一遍（只比最近 30 天到表末），不一致写一句「交易日历核对」，以手工表为准。

更新步骤（2027 年的休市安排公布后，上线后第一件要跟的事）：

1. 取交易所公告的年度休市安排，同时用 baostock 核对：`baostock_client.query("query_trade_dates", start_date="2027-01-01", end_date="2027-12-31")` 看每天的 `is_trading_day`。
2. 在 `sse.json` 的 `closed` 里加入 2027 年的休市工作日（按日期升序），把 `covered_through` 改到 `2027-12-31`，更新 `source`。
3. 跑 `.venv/bin/python -m pytest -q tests/test_calendar_markets.py tests/test_cn_calendar_notice.py`。这两个文件里有写死 2026-12-31 与 2027 年的断言（范围外报 `calendar_not_covered`、剩余天数的提醒文案），扩表后要把它们挪到新的年份——这是预期内要改的测试，不是改坏了美股。
4. 把探活用例 `test_sse_2026_matches_baostock_day_by_day` 照新的一年复制一条（年份、天数 365），联网跑 `tests/test_cn_live.py`，确认手工表与 baostock 逐日一致。
5. 更新 [roadmap](../roadmap.md) 的这一条后续项。

## 申万对照表

申万文件里只有行业代码，代码对应的一级行业名要随仓库维护：`config/cn/sw_industry_names.json`（`level1_by_prefix`：代码前缀 → 一级行业名，`prefix_length`：前缀长度）。`科技成长` 的清单（电子、计算机、通信、电力设备、医药生物、国防军工）按这里的一级行业名匹配，所以名字必须与配置里的清单逐字一致。

**这份表是凭记忆按 2021 版 31 个一级行业写的，没有与真实文件对过**（文件里 `source` 与 `checked_on` 两个字段写着 unverified）。R3 的核对步骤：

1. 下载真实文件（`https://www.swsresearch.com/swindex/pdf/SwClass2021/StockClassifyUse_stock.xls`，若 URL 已变先找到现在的下载地址），看行业代码的格式（几位、是否 `NN0000` 结构）、列名（适配器假设 `股票代码`、`行业代码`）与文件类型。**若是 `.xlsx`**：`requirements.txt` 里已加 `openpyxl`，读表按文件头自动选；否则解析失败会走 baostock 备源。
2. 逐个前缀与名称对照真实文件的一级行业，改 `level1_by_prefix` 与 `prefix_length`，把 `source` 与 `checked_on` 换成真实来源与核对日期。
3. 随便取三只股票（如 `600089.SH` 特变电工应落在「电力设备」）手算归类，与 `data.registry --market cn fetch sector --ticker 600089.SH` 的结果比；再核对 `v3.tech_growth` 里每个名字都出现在对照表里。
4. 新版本的申万分类调整一级行业时重复这四步。

## 快照与简称文件在哪、怎么重建

都在仓库本地的 `.local/cn-workbench/`（不入库，`core/constants.py::CN_WORKBENCH_DIR`）：

| 文件 | 内容 | 谁写 | 坏了怎么办 |
| --- | --- | --- | --- |
| `.local/cn-workbench/universe/YYYY-MM-DD.json` | 股票池快照（名称、日期、来源、主板代码、名称对照、各板块丢弃计数）；文件名的日期是拉取当天，同一天重拉覆盖 | `universe` 族（每次 `facts --market cn run` 的第一族） | 最新一份读不出来或没有代码是错误，**不会用空名单继续**；`facts` 会退到关注列表。删掉坏文件（或不管它）后重拉：`data.registry --market cn fetch universe` 或下一次 `facts --market cn run` |
| `.local/cn-workbench/names.json` | 代码 → 中文简称（`600089.SH` → `特变电工`） | 股票池族（成分名称）与采集末尾的简称补取（关注列表、持仓、行业 ETF、基准里还没有简称的代码） | 缺失或损坏读作空（页面显示裸代码），删掉后由下一次采集重新补取 |

**快照超过 `v3.universe_stale_days`（10）个自然日没更新，简报「提醒」段写「股票池快照 … 起未更新」**；首次运行之前没有快照，`facts --market cn run` 的第一族会拉出第一份。两个文件都只在本机，换机器要重拉。

## R3 核对清单：手写夹具里所有假设的厂商形状

阶段二的全部解析函数与夹具（`tests/fixtures/cn/`）都是按下面的假设写的，**没有一项对过真实响应**。上线第 3 步（R3）按顺序手动核对：每一项都取一份真实响应，对照夹具与解析函数；不同则**只改解析函数、常量与夹具**，回到对应模块（`data/sources/cn_*.py`）修正，不动适配器。

| 数据源 | 要核对的假设 |
| --- | --- |
| 腾讯日线（`cn_tencent`） | 返回 JSON 的 `code` 为 0；行数据在 `data[<code>]["day"]`；每行列序「日期、开、收、高、低、成交量（手）」，多出的列忽略；市场代码写法（`sh600089`、`sz000001`、指数 `sh000300`）；整页为空且不是第一页时停 0.6 秒重试一次；每页 500 根、`param=<code>,day,<start>,<end>,500` 能往回分页 |
| baostock（`cn_baostock`、`cn_csindex`、`cn_fundamentals`、`cn_sector`） | `query_history_k_data_plus` 的字段名（`preclose`、`tradestatus`、`volume`（股）等）与 `adjustflag` 取值（2 前复权、3 未复权）；`query_dividend_data(yearType="operate")` 的 `dividOperateDate`、送股与转增、现金分红字段与「ratio = 1 + 送股 + 转增」的算法；`query_hs300_stocks` 的 `code`、`code_name`；`query_stock_industry` 的 `industry`（形如 `C38电气机械和器材制造业`）；`query_profit_data` 的 `statDate`、`pubDate`、`MBRevenue`、`netProfit`（累计值）；`query_trade_dates` 的 `calendar_date`、`is_trading_day` |
| 中证指数公司行情（`cn_index`） | `index-perf` 的参数与返回字段（`tradeDate` 为 YYYYMMDD）；**`tradingVol` 的单位假定为万手，×1,000,000 换成股**——换算错一个数量级会让流动性与成交额全错，要用一只已知成交额的日子核对 |
| 中证指数公司成分文件（`cn_csindex`） | 下载链接（OSS 上的 `000300cons.xls`）是否仍有效；表头是中英双语（`成分券代码Constituent Code`，取中文前缀），列名 `成分券代码`、`成分券名称`；2026-11-11 的名单是 300 只（主板 247、创业板 33、科创板 20），同日主板数应在 200–300 |
| 申万（`cn_sw`） | URL、文件类型（`.xls` 还是 `.xlsx`）、列名（`股票代码`、`行业代码`）、行业代码格式与前缀长度、证书链情况；对照表的前缀与名称（见上节） |
| 东方财富（`cn_eastmoney`） | 新闻搜索 JSONP 的结构（标题含 `<em>`、时间为上海时间）；预约披露 `RPT_PUBLIC_BS_APPOIN` 的字段；三大报表 `RPT_DMSK_FN_INCOME` / `_BALANCE` / `_CASHFLOW` 的字段映射（营业收入、营业利润、净利润、资产、负债、经营现金流等）与累计值拆单季的口径；国债收益率 `RPTA_WEB_TREASURYYIELD` 的两个列 `EMM00588704`（2 年）与 `EMM00166466`（10 年）；公告备源 `np-anotice-stock` 的结构；**停牌表 `RPT_CUSTOM_SUSPEND_DATA` 的服务端过滤 `SUSPEND_END_DATE>=窗口起点` 会不会把「结束日为空」的持续停牌排除在外**（代码把没有结束日的记录按「持续到窗口末」处理，但若接口根本不返回它们，这类停牌就漏了）；分页上限与排序是否有效 |
| 巨潮（`cn_cninfo`） | `hisAnnouncement/query` 的 `stock=代码,orgId`（orgId 按 `gssh0` / `gssz0` + 代码推断）、`seDate` 窗口、`hasMore` 翻页、毫秒时间戳按上海时区取日期、PDF 链接前缀；预约披露 `getPrbookInfo` 的整体形状与 `SECCODE`、`F001D`（最没把握） |
| 腾讯行情（`cn_quote`） | `qt.gtimg.cn/q=` 的行格式（`v_sh600089="1~名称~代码~…"`，GBK），每次 60 只 |

**其余核对**：核对结果记进 [CHANGELOG](../../CHANGELOG.md) 或本文；对 R3 全部形状核对完之前，不要装 A 股的定时任务（R5）。

## R3 核对结果（2026-11-13）

用真实响应核对后改动的地方（夹具也已换成真实形状）：

| 数据源 | 夹具里的假设 | 真实情况 |
| --- | --- | --- |
| baostock 复权事件 | 送股字段 `dividStockPsBeforeTax` | 字段是 `dividStocksPs`（送股）与 `dividReserveToStockPs`（转增）；原写法漏掉送股，比亚迪 10 送 8 转 12 的比例成了 2.2，现在是 3.0 |
| baostock 客户端 | 一把锁、35 秒期限 | 期限把排队等锁的时间也算进去，并发时排队的调用超时并连带熔断；改为调用方先排队、期限只管真正的调用。另外库自带的收发循环没有超时，服务端关连接时 `recv` 返回空字节会永远空转并占住锁（之后所有调用超时）；客户端把它换成带 25 秒 socket 超时、连接被关即抛 `ConnectionError` 的版本。修复前三次采集日线只成功 17–29 只（`208/255` 是 baostock 偶发卡死的第一次），修复后 255/255 |
| 中证成分文件 | 地址在 `csi-web-dev.oss-…aliyuncs.com`、列名「成分券」 | 该地址 403；现用 `https://oss-ch.csindex.com.cn/static/html/csindex/public/uploads/file/autofile/cons/000300cons.xls`，列名是「成**份**券代码 / 成**份**券名称」，300 只 |
| 中证指数行情 | `tradingVol` 为万手，×1,000,000 | 已经是股数（`1.61199262E10`），与腾讯指数「手」×100 一致 |
| 申万 | 每只股票一行，取第一行 | 文件有 12,934 行，每只股票保留历史上的每一次分类（`计入日期`），当前行业是计入日期最新的一行；默认 User-Agent 得到 HTTP 508，要带浏览器 User-Agent；证书链仍然验不过，`verify=False` 保留；31 个一级行业的前缀与名称与 `SwClassCode_2021.xls` 逐项相同 |
| 东方财富停牌 | `RPT_CUSTOM_SUSPEND_DATA`，按起止日期过滤 | 报表不存在；真实报表是 `RPT_CUSTOM_SUSPEND_DATA_INTERFACE`，**只接受 `(MARKET="全部")(DATETIME='日期')`**（那一天处于停牌的清单），所以改成每个交易日问一次，进程内缓存 1 小时 |
| 巨潮预约披露 | 不带 `market`，用 `pageNum` 翻页，字段 `SECCODE`、`F001D` | 必须带 `market`（`shmb`、`szmb`），字段是小写 `seccode`、`f002d_0102`（首次预约）至 `f006d_0102`（实际披露），翻页字段试过五个名称都不生效（每页固定 10 行、第一页重复），整表读不了；备源改成按 `stockCode` 逐只询问（懒加载），没有排期时 `prbookinfos` 为 `null`，按「未知」处理 |

核对通过、未改动的：腾讯日线（含指数 `sh000300`）、baostock 日线 / 前复权 / 前收盘 / 交易状态、东方财富新闻 JSONP、预约披露 `RPT_PUBLIC_BS_APPOIN`、国债收益率（10 年减 2 年 0.3771）、公告备源、巨潮公告、腾讯行情简称、日历逐日比对（`test_cn_live`）。

## 与上线步骤的关系

R3 的完整步骤（探活、手动采集、核对覆盖率、按耗时决定 19:00 是否后移）见 [daily-run.md](daily-run.md#a-股每日任务v34-阶段二)，R0–R6 总览见 [local-service.md](local-service.md#v34-阶段二上线步骤-r0-到-r6需用户逐步授权未执行)。
