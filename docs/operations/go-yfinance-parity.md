# go-yfinance 对照（v4 第 0 期闸门）

## 闸门结论

**（a）通过，口径是用户裁决的办法 A：`adj_close` 按相对容差 5e-6 比较，其余字段仍逐位相等。**

最初按逐位相等比较时，只有日线的复权收盘价 `adj_close` 对不上（NVDA、AAPL、KO；ARM 完全一致）。原因不在 go-yfinance 或 Go 封装：**Yahoo 返回的复权收盘价本身每次请求都在抖动，现有的 Python 生产链路紧接着请求两次，同样对不上自己**（见下一节）。当时按验收标准没有放宽比对，把四个处理办法交给用户；用户在 2026-12-07 选了办法 A（见「裁决」一节）。

| 项 | 结果 |
| --- | --- |
| 日线（AC-27） | 通过：交易日集合、跳过日期、开高低收、成交量、拆股系数逐位相等，`adj_close` 在相对容差 5e-6 内；裁决后连续三次联网重跑都是 0 处差异 |
| 财报日（AC-28） | 通过，10 只全部相同 |
| 资讯（AC-29） | 通过，10 只都取到且条数达标 |
| 异常（AC-30） | 通过，无效代码与空区间都是 `ErrEmpty` |
| 经代理（AC-31） | 可用；并发 4 取 10 只全部成功，429 次数 0 |

容差只用在 `adj_close` 一个字段上，由 `yahooparity.AdjCloseTolerance` 定义，`TestAdjCloseToleranceIsRelativeAndInclusive` 与 `TestToleranceDoesNotApplyToOtherFields` 锁定边界（含边界、相对而非绝对、其他字段不受影响）。代价与以前说的一样：复权价小于百万分之五的真实偏差会漏过。

## 原因：Yahoo 的复权收盘价不是确定值

2026-12-06 02:53:54Z 用现有 Python 链路（`bars.fetch_history` + `normalize_history`，yfinance 1.7.0）对同一区间紧接着请求两次，并与几分钟前导出的参照比较。变化的字段只有 `adj_close`：

| 股票 | 交易日 | Python 两次之间不同的天数 | 最大相对差 | 最大绝对差 | 参照与当时 Python 不同的天数 | 参照与 Go 不同的天数（`yahoo-compare`） | Go 最大相对差 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| NVDA | 2747 | 1635 | 1.49e-06 | 0.000046 | 1637 | 1570 | 1.6e-06 |
| AAPL | 2747 | 2029 | 8.43e-07 | 0.000077 | 2043 | 1933 | 1.1e-06 |
| KO | 2747 | 1982 | 7.53e-07 | 0.000027 | 2039 | 2048 | 9.3e-07 |
| ARM | 810 | 0 | 0 | 0 | 0 | 0 | 0 |

原始值（取整之前）是 float32 精度，两个库都一样在变。例如 KO 2016-01-04：

| 取数方 | 第一次 | 第二次 |
| --- | --- | --- |
| Python | 30.206933975219727 | 30.206920623779297 |
| Go | 30.206924438476562 | 30.20692253112793 |

只取 61 天的短区间时同样抖动，所以和区间长短无关。没有分红的 ARM（复权收盘等于收盘）一次也不差；开高低收在三只有分红的股票上也全部相等，说明请求、时区、取整这条链路是对齐的。

复现（当时的做法，Python 导出脚本已删除）：连续执行两次 `python -m scripts.contracts.export_yahoo --output <临时目录>`，比较两份 `bars_KO.json`。

## 已尝试的修正

- 核对请求：两个库访问同一主机同一路径（`query2.finance.yahoo.com/v8/finance/chart`），区间按纽约 0 点换算、结束日加一天，不修复、不自动复权。
- 核对换算：两边都取浮点数的最短十进制串做银行家舍入；开高低收逐日相等，证明换算一致。
- 同一实现重复请求、缩短区间：抖动依旧（见上），因此换参数、补 crumb 或重试都消不掉。
- 抖动无法在代码里消除，所以没有改请求或取整，而是由用户裁决比对口径。

## 裁决

用户在 2026-12-07 选择办法 A。四个办法如下，A 为已采用：

| 办法 | 做法 | 代价 |
| --- | --- | --- |
| **A（已采用）** | `adj_close` 按相对容差比较（`|Go − Python| / |Python| ≤ 5e-6`，含边界），其余字段仍逐位相等；5e-6 约为实测最大值 1.6e-6 的三倍 | 改闸门标准；复权价小于百万分之五的真实偏差会漏过 |
| B | `adj_close` 少比几位小数 | 舍入边界上仍会零星不等，闸门结果随机 |
| C | 不比 Yahoo 的复权收盘，由本地用收盘价和分红事件计算 | 结果确定，但口径与现在的 Python 不同，要另做对照 |
| D | 保持逐位相等 | 任何客户端（包括现在的 Python）都过不了，第 3 期无法开工 |

第 3 期设计采集时仍要注意：同一天的 `adj_close` 每次取回都可能不同，不能用它判断「数据变了」（现在的 Python 判断拆股口径时就不看它）。

## 比对项

| 项（迁移设计 §6.5） | 比对与判定 | 本次 |
| --- | --- | --- |
| 日线 | NVDA（2024-06-10 拆股）、AAPL（2020-08-31 拆股）、KO（高分红）、ARM（2023-09-14 上市），2016-01-01 起；`HistoryParams{AutoAdjust: false, Actions: true, Repair: false}`；与 `normalize_history` 的产出逐日比较开高低收、成交量、拆股系数（6 位小数字符串，逐位相等），复权收盘按相对容差 5e-6（含），交易日集合与跳过日期集合 | 全部相同，三次重跑都是 0 处差异 |
| 财报日 | 10 只（AAPL MSFT NVDA AMZN GOOGL META TSLA AVGO KO ARM）下一个财报日与 `earnings.fetch_next` 相同，含「没有」 | 相同 |
| 资讯 | 同 10 只：都不报错；每条标题与链接非空、发布时间为 UTC；参照非 0 时条数不少于参照的一半；链接不重合只记录 | 通过 |
| 异常 | `ZZZZNOTREAL` 与一个周末空区间返回的错误种类；429 的映射 | 都是 `ErrEmpty`；429 未遇到 |
| 网络 | 经 `HTTPS_PROXY`（`client.WithProxy`）可用；单只与并发 4 的耗时、是否限流 | 单只 3.9–6.4s（十年日线）；并发 10.7–13.2s，无限流 |

无效代码时 Yahoo 回 404，go-yfinance 报 `resource not found`；周末区间回一个没有任何行的结果、不报错，封装按 Python 的 `BarsUnavailable` 归为 `ErrEmpty`。本次对照没有遇到 429，`ErrRateLimited` 的映射只由离线测试覆盖（`TestErrorMapping`、`TestUnknownFailureIsExplainedByAProbe`）。

## 重跑

> **第 6 期说明**：下面的命令用到的 `python -m scripts.contracts.export_yahoo` 与 `ia yahoo-compare` 已随 Python 一并删除（Python 一侧的导出脚本最后在 `68e8a440` 的 `scripts/contracts/`，`ia yahoo-compare` 的实现随 `ia` 的这一版一起删除）。当前分支不能再照这一节重跑；它们证明过什么、结果与逐位相等口径下的差异清单都保留在本文，作记录。要重新对照 Yahoo，需要在 `68e8a440` 的检出里导出，再把产物与 Go 的 `go test -tags live` 结果自己比。

在仓库根目录，参照导出后尽快对照（复权价与资讯都随时间变化）。本机访问 Yahoo 走代理时两步都要设 `HTTPS_PROXY`；代理偶尔掉线，失败先查代理再怀疑库。

```bash
HTTPS_PROXY=http://127.0.0.1:1082 .venv/bin/python -m scripts.contracts.export_yahoo
cd backend
HTTPS_PROXY=http://127.0.0.1:1082 go test -tags live ./internal/marketdata/datasource/yahoo/... -v -count=1
HTTPS_PROXY=http://127.0.0.1:1082 go run ./cmd/ia yahoo-compare --diffs <文件>
```

通过时 `--diffs` 的文件只有表头；不通过时每处差异一行。**升级 go-yfinance 前必须重跑这三步**；yfinance 升级后也要重新导出参照。

## 已知差异与处理

| 差异 | 处理 |
| --- | --- |
| go-yfinance 的 `chartBarAt` 在 `adjclose` 为 null 时把 `AdjClose` 填成 `Close`；`filterValidBars` 还会把开高低收全空但有成交量的行整行丢掉。Python 的 `normalize_history` 对前者记跳过日期，对后者也记跳过日期 | 封装不再经 `ticker.History`，自己读 chart 响应（`datasource/yahoo/chart.go`），按 yfinance 的规则取行：只有整条 `adjclose` 序列缺席时才用收盘价顶替，序列里的 null 保持缺失、该日记进跳过日期；开高低收、复权价、成交量、分红、拆股全空的行才丢弃。离线对照 `TestChartAnswerIsReadLikePython`，标准答案由 `python -m scripts.contracts.yahoo_chart` 用线上同一套代码从同一份原始响应生成 |
| `adj_close` 抖动（float32 精度，每次请求都不同） | 相对容差 5e-6（办法 A）；实测最大相对差 1.6e-6。如果以后超过容差，先重跑确认不是偶发，再回到这里重新裁决 |
| 连接失败（代理掉线）被 go-yfinance 报成鉴权错误或解析错误，搜索接口还丢掉状态码 | 封装对认不出种类的失败再发一次最小的搜索请求：连不上记 `ErrNetwork`，429 记 `ErrRateLimited`（`datasource/yahoo/errors.go`） |
| go-yfinance 把缺失的成交量报成 0；Python 跳过缺失值、保留真实的 0 | 无法区分，按 0 保留。本次 4 只股票两边都没有跳过日期，也没有成交量为 0 的日子 |
| 财报日按本机时区从时间戳取日期（两边都是） | 对照与参照要在同一时区的机器上跑；本次为 UTC+8 |
| GOOGL 资讯两边都是 0 条 | 过滤规则相同（`relatedTickers` 不含该代码即丢弃）；参照 0 条时只要求不报错 |
| 资讯的搜索结果会在几分钟内变化 | 只记录不判失败；NVDA 在 `go test` 那次与参照没有相同链接（标题见下），几分钟后的 `yahoo-compare` 20 条全部相同，裁决后的三次重跑里 NVDA、TSLA 又没有相同链接 |

## 批量采集前的低并发压测

第 3 期开工时做（2026-12-07 14:33Z，经代理 `127.0.0.1:1082`）：一个 `yahoo.Client`，按采集时的用法取每只股票近一个月日线和财报日。

| 代码数 | 请求数 | 并发 | 总耗时 | 成功 | 失败 | 限流（429） |
| --- | --- | --- | --- | --- | --- | --- |
| 30 | 60 | 4 | 23.8s | 60 | 0 | 0 |

```bash
cd backend
HTTPS_PROXY=http://127.0.0.1:1082 go test -tags live -run TestLowConcurrencyLoad ./internal/marketdata/datasource/yahoo/ -v -count=1
```

同一天封装改为**全进程共用一个 AuthManager**（cookie 与 crumb 只取一次，并发请求不再互相覆盖共享 client 的 cookie），日线与财报日由封装自己读响应，不再每次新建 go-yfinance 的 Ticker。改完后重新导出参照并联网对照（14:34Z，`ia yahoo-compare`）：结论「通过」，日线 0 处差异，财报日 10 只全部相同。

## 本次结果

版本：yfinance 1.7.0，go-yfinance v1.8.0；参照导出于 2026-12-06 02:47:32Z，日线截至 2026-12-04。

**逐位相等口径下的第一次对照（2026-12-06，已被办法 A 取代，保留作证据）**：`go test -tags live`（约 02:52Z）的 `TestParityBars` 失败，NVDA 1541 处、AAPL 2018 处、KO 2016 处，ARM 通过，全部是 `adj_close`；`ia yahoo-compare`（02:54:46Z）NVDA 1570、AAPL 1933、KO 2048、ARM 0 处，结论「未通过（日线）」。那次的全部差异（5551 行：股票、日期、字段、Python 值、Go 值）在 [go-yfinance-parity-exact-diffs.csv](go-yfinance-parity-exact-diffs.csv)；Python 自比的结果见「原因」一节。

**办法 A 口径下的重跑（2026-12-07，用同一份参照）**：`ia yahoo-compare` 连续三次（02:04Z、02:05Z、02:07Z）结论都是「通过」，退出码 0，日线 0 处差异，`--diffs` 文件只有表头；`go test -tags live ./internal/marketdata/datasource/yahoo/... -count=1` 全部通过（`TestParityBars`、`TestParityEarnings`、`TestParityNews`、`TestErrorsLive`）。参照导出已过一天，说明容差对跨日的抖动也够用。下面是第三次的原样输出。

### `ia yahoo-compare` 的输出（裁决后第三次重跑，原样）

结论：通过

运行时间：2026-12-07T02:05:58Z；代理：http://127.0.0.1:1082

#### 日线

日线口径：adj_close 相对容差 5e-6（含），其余字段逐位相等

| 股票 | Python 交易日 | Go 交易日 | Python 跳过 | Go 跳过 | 差异数 | 结果 | 区间 | 单只耗时 | 参照导出时间 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| NVDA | 2747 | 2747 | 0 | 0 | 0 | 通过 | 2016-01-01..2026-12-04 | 4.1s | 2026-12-06T02:47:32+00:00 |
| AAPL | 2747 | 2747 | 0 | 0 | 0 | 通过 | 2016-01-01..2026-12-04 | 3.9s | 2026-12-06T02:47:32+00:00 |
| KO | 2747 | 2747 | 0 | 0 | 0 | 通过 | 2016-01-01..2026-12-04 | 3.9s | 2026-12-06T02:47:32+00:00 |
| ARM | 810 | 810 | 0 | 0 | 0 | 通过 | 2016-01-01..2026-12-04 | 3.9s | 2026-12-06T02:47:32+00:00 |

#### 财报日（today = 2026-12-06，参照导出时间 2026-12-06T02:47:32+00:00）

| 股票 | Python | Go | 结果 | 错误 |
| --- | --- | --- | --- | --- |
| AAPL | 2027-01-29 | 2027-01-29 | 通过 |  |
| MSFT | 2027-01-28 | 2027-01-28 | 通过 |  |
| NVDA | 2027-02-25 | 2027-02-25 | 通过 |  |
| AMZN | 2027-02-05 | 2027-02-05 | 通过 |  |
| GOOGL | 2027-02-04 | 2027-02-04 | 通过 |  |
| META | 2027-01-28 | 2027-01-28 | 通过 |  |
| TSLA | 2027-01-28 | 2027-01-28 | 通过 |  |
| AVGO | 2026-12-10 | 2026-12-10 | 通过 |  |
| KO | 2027-02-09 | 2027-02-09 | 通过 |  |
| ARM | 2027-02-04 | 2027-02-04 | 通过 |  |

#### 资讯（参照导出时间 2026-12-06T02:47:32+00:00）

| 股票 | Python 条数 | Go 条数 | 相同链接 | 结果 |
| --- | --- | --- | --- | --- |
| AAPL | 20 | 20 | 4 | 通过 |
| AMZN | 20 | 20 | 4 | 通过 |
| ARM | 17 | 19 | 15 | 通过 |
| AVGO | 20 | 20 | 5 | 通过 |
| GOOGL | 0 | 0 | 0 | 通过 |
| KO | 19 | 19 | 15 | 通过 |
| META | 20 | 20 | 7 | 通过 |
| MSFT | 20 | 20 | 5 | 通过 |
| NVDA | 20 | 20 | 0 | 通过 |
| TSLA | 20 | 19 | 0 | 通过 |

NVDA 两边没有相同链接，标题并列（只记录，不判失败）：

| Python | Go |
| --- | --- |
| 3 Businesses That Get Better as They Get Bigger. I’d Hold Them for a Decade. | Dow Jones Futures Fall With Nvidia In Focus. 23-Hour Trading About To Start. |
| Does Elon Musk Have the Votes for a Tesla-SpaceX Merger? | Elon Musk Calls SpaceX’s GPU Rental Offers ‘Eye-Wateringly High’ — Here’s What CRWV And NBIS Are Charging |
| Here's What Would Get Me off the Sidelines on Palantir Stock | The Best 3 ETFs to Buy for 2027 That Don't Lean on AI Stocks |
| Dow Jones Futures: S&P 500 Breaks Support, Nvidia Delays 10-Q; Four Stocks In Buy Areas | Asia shares edge down, with wary eye on Nvidia |
| History Shows: Since 1946, 8 of 13 S&P 500 Bear Markets Also Had Recessions. Here's Why the Recent Stock Market Correction Might Not Be That Bad. | $1,000 in AMD 10 Years Ago Is Worth $52,889 Today. $1,000 in the S&P 500? Just $3,329 |
| Ford's Latest Move in Europe Shows Why Detroit Wants Chinese Cars Banned in America | U.S. stock index futures fall as markets weigh rate hike risks, Nvidia relief |
| Prediction: The AI Trade Will Do This by the End of 2027 | Zscaler (ZS) Unveils AI Guard To Inspect Live Audio Threats In Enterprise AI |
| The Lawyer With Unenviable Task of Investigating What Happened at Nvidia | SpaceX's 180-Day IPO Lockup Ends Dec. 8. Here's the Price at Which I Think the Stock Is a Buy. |
| Jim Cramer Says Put Half Your Savings in Index Funds as a Hedge Against Your Own Mistakes | Goldman Warns of “Not Enough Data Center Shells” by 2028. Micron Has 75% of 2027 Sold |
| Amazon Just Launched a Frontier AI Model That Runs Entirely on Its Own Chips. Here's What That Means For Nvidia Investors. | Stock Futures Edge Higher Ahead of Historic 23-Hour Trading Launch and Fed Week |
| VTI Owns About 3,500 Stocks. This S&P Fund Owns About 1,500 for the Same 0.03% Fee | Why Are Broadcom (AVGO) Shares Falling On AI Demand And Regulatory Worries? |
| Costco Has Beaten the Market for Years. Can It Keep Going in 2027? | Cramer Says Jensen Huang Needs a Trump Pardon to Keep Running Nvidia |
| Mark Zuckerberg, Meta give Wall Street something to consider | Prediction: Here's Where I Expect the Stock Market to Finish 2027 |
| AMD and Nvidia Are 2 of the Leading AI Chip Companies. Here’s the One I’d Invest in Today | Why AI Wiz Turned Hedge Fund Manager Leopold Aschenbrenner is Bearish on Nvidia and Bullish on These AI Stocks |
| 3 AI Chip Stocks to Watch Beyond Nvidia Stock้อน | Nvidia Turned $1,000 Into $62,810 in 10 Years, Even After Falling 42% Since October |
| ‘I Don’t Dispute That There Is Smuggling’: 5 Takeaways From Nvidia CEO Jensen Huang’s House Interview | Macro Hedge Funds Just Couldn’t Resist the AI Stock Boom |
| Maybe We'd Like to See These Guys Broken Up': Elizabeth Warren Takes Aim at Nvidia | 1 Reason Alphabet Could Be the Best Quantum Computing Stock to Buy Before 2027 |
| Nvidia faces major governance and financial transparency risk | These 2 Stocks Dropped in 2026. Here’s Why They Could Bounce Back Next Year |
| Better AI Stock: Anthropic vs. Nvidia | Washington Just Approved 1 Million AI Data Centers in Space. Elon Musk's Head Start Could Be Worth Billions. |
| Lucid’s Deliveries Slipped. Gravity Gave Investors an Intriguing Silver Lining. | Is Sandisk Stock a Buy Right Now? |

TSLA 两边没有相同链接，标题并列（只记录，不判失败）：

| Python | Go |
| --- | --- |
| Tesla Said Little About a SpaceX Merger. Bettors Still Give It 90% Odds, Gene Munster Says | ‘90% safety company’: Flying car CEO touts $1B in pre-orders and weighs in on Tesla’s Roadster |
| Does Elon Musk Have the Votes for a Tesla-SpaceX Merger? | Musk Says Anthropic’s Founders Left OpenAI Because They “Didn’t Trust Sam Altman for Good Reason.” Microsoft Backs OpenAI |
| Tesla And 2 Other Insider Owned Growth Stocks To Watch | Could Tesla’s robotaxis become a multibillion-dollar cash machine? |
| Musk Is “99% Confident” FSD Will Work Everywhere on Earth. China Just Gave Only a Partial Nod | Tesla Owners Have a New Holiday Deal to Consider—From SpaceX |
| Elon Musk’s Tesla Stake Has Lost $55 Billion Since Last December. Pledged Shares Fell to 207 Million From 236 Million | At 67, He’ll Buy One of Tesla’s First Cybercabs and Let It Run Rides While He Golfs. The $40,000 It Nets Him Will Cost $5,652 in Social Security and Medicare Tax, Though He Already Collects His Check |
| Musk Says “Demand Exceeds Production Right Now” at Tesla. Europe’s November Numbers Back Him | What SpaceX’s Plans to Rent AI Computing Capacity Means for Anthropic |
| Tesla's European Comeback Is in Full Swing, but There's a Catch | Jensen Huang Says ‘Physical AI Has Arrived.’ These Are the Top 10 Robotics and Physical AI Stocks Already Making Money From It. |
| Musk Says Robotaxi Is “Coming Soon” to Las Vegas and Arizona. Waymo Already Drives Phoenix | Jim Chanos Says Uber “Trades at Only 2x Revenues,” About What Waymo Is Worth. That’s a Warning for Tesla |
| Elon Musk Told Tesla Shareholders ‘Money Is So Necessary Today’ but Said 10 Years From Now, Currency in the Conventional Sense ‘Most Likely Will Not’ Be Relevant | Billionaire Ron Baron’s Baron Capital Has 36.6% of Its $59.8 Billion Stock Portfolio in One Stock, SpaceX |
| Tesla (TSLA) Stock Still Looks Expensive Despite Its 68% Run | Here's When Betting Markets Expect a SpaceX-Tesla Merger to Happen |
| Musk Says AI Won’t Shrink Tesla’s Software Team: Others Say It Will, “but That’s Not True of Us” | Business People: C.H. Robinson taps former Tesla exec to lead HR |
| Intel Is Up 45% in a Year. Doubling Its Server Chip Capacity Is “Still Not Enough.” Time to Buy? | Tesla (TSLA) Sets New FSD And Optimus Timelines As Cybercab Plan Takes Shape |
| The Humanoid Robot Stock Nobody Is Talking About Could Be 2027's Biggest Winner | SpaceX and Tesla Are Closing In on a Merger. Should You Buy SpaceX Stock Before They Do? |
| Priced for Perfection: 5 High-Flying Stocks That Can’t Risk an Earnings Miss | Why Is Nobody Talking About the Hidden Risk in a SpaceX and Tesla Merger? |
| Musk Calls “a $2 Trillion Budget Deficit” Every Year “Pretty Significant.” Interest Now Tops Defense Spending | Musk Says EU-Wide and China FSD Approval Could Come “This Month.” That’s a New Front Against BYD |
| Musk Says Cybercab Could Make “About 10 Times the Profit of the Cybertruck.” Uber and Lyft Are on the Other Side | Musk Wants a Cybercab “Every 5 Seconds.” Around the Clock, That’s 6.3 Million a Year |
| Tesla’s Fremont Optimus Line Is “Installed & Commissioned” at 1 Million a Year. But There’s a Price | Tesla Stock Climbed About 23% From Nov. 20 to Dec. 3. Here's the Price at Which I Think It's a Buy. |
| No Tesla App Store: Musk Says Its Install Base Is “Off by a Few Orders of Magnitude” From iOS | Will SpaceX Buy Tesla? Gary Black Sees a Year-End Deal, Warns SpaceX Stock Could Fall Up to 20% |
| If You Had Invested $10,000 in Tesla Instead of an S&P 500 ETF, How Much Would You Have Today? | Elon Musk and Jensen Huang Agree on AI's Biggest Bottleneck. 2 Industrial Stocks That Sell the Fix. |
| Tesla’s Robotaxi Is “Coming Next” to Las Vegas, Where Uber Already Runs Driverless Rivals |  |

#### 并发

并发 4 取 10 只近一年日线：总耗时 10.7s，成功 10，429 次数：0

#### 异常

| 情形 | 请求 | 错误种类 | 结果 | 错误信息 |
| --- | --- | --- | --- | --- |
| 无效代码 | ZZZZNOTREAL 2026-11-29..2026-12-06 | ErrEmpty | 通过 | daily bars of ZZZZNOTREAL: yahoo: no data: failed to fetch history: resource not found |
| 空区间（周末） | NVDA 2024-06-08..2024-06-09 | ErrEmpty | 通过 | daily bars of NVDA 2024-06-08..2024-06-09: yahoo: no data |

### NVDA 资讯标题并列（裁决前 `go test` 那次，没有相同链接）

| Python | Go |
| --- | --- |
| 3 Businesses That Get Better as They Get Bigger. I’d Hold Them for a Decade. | Is Nvidia (NVDA) Entering Its Biggest Governance Crisis Yet? |
| Does Elon Musk Have the Votes for a Tesla-SpaceX Merger? | NVDA Stock Drops After-Hours: Nvidia’s Jensen Huang On Another Capitol Hill Hot Seat Next Week |
| Here's What Would Get Me off the Sidelines on Palantir Stock | S&P 500, Nasdaq End Lower Amid Nvidia Weakness, While Quantum Security Risks Weigh On Bitcoin —  NVDA, TSLA, IBM, ANT In Focus |
| Dow Jones Futures: S&P 500 Breaks Support, Nvidia Delays 10-Q; Four Stocks In Buy Areas | Nvidia Stock (NVDA) Dives over 7% Despite Praise from Goldman Sachs |
| History Shows: Since 1946, 8 of 13 S&P 500 Bear Markets Also Had Recessions. Here's Why the Recent Stock Market Correction Might Not Be That Bad. | Sen. Elizabeth Warren Suggests Breaking Up Nvidia. What a Split Would Mean for NVDA Stock — and for the Broader Market. |
| Ford's Latest Move in Europe Shows Why Detroit Wants Chinese Cars Banned in America | NVDA Stock Drops On Another 10-Q Delay: ‘No Explanation Will Make It Look Good,’ Says Futurum Chief Analyst |
| Prediction: The AI Trade Will Do This by the End of 2027 | NVIDIA Corporation (NVDA) is Attracting Investor Attention: Here is What You Should Know |
| The Lawyer With Unenviable Task of Investigating What Happened at Nvidia | Stock Futures Slide As AI Fears Rattle Tech — NVDA, S, AMZN In Focus, While Jobs Data Looms |
| Jim Cramer Says Put Half Your Savings in Index Funds as a Hedge Against Your Own Mistakes | NVDA Stock Tumbles Overnight: Morningstar Says Nvidia’s November Selloff Sent Shockwaves Through ETFs |
| Amazon Just Launched a Frontier AI Model That Runs Entirely on Its Own Chips. Here's What That Means For Nvidia Investors. | NVDA, CRWV, ORCL, AMD, AVGO Stocks Plunge After Report Says OpenAI Trails Internal Sales Target |
| VTI Owns About 3,500 Stocks. This S&P Fund Owns About 1,500 for the Same 0.03% Fee | S&P 500, Nasdaq End Higher As Investors Digest Jensen Huang’s Public Testimony —  NVDA, COIN, AI, TSLA In Focus |
| Costco Has Beaten the Market for Years. Can It Keep Going in 2027? | Dan Ives Says He’s More Likely to Play In NBA Than See Jensen Huang Leave Nvidia Within a Year — Calls NVDA CEO’s Comeback ‘Godfather Part Two’ |
| Mark Zuckerberg, Meta give Wall Street something to consider | NVDA, MU: Why BofA Sees No Slowdown in Chip Demand |
| AMD and Nvidia Are 2 of the Leading AI Chip Companies. Here’s the One I’d Invest in Today | Jensen Huang Says JD Vance Called Once, Trump Called Him Twice, But He Didn’t Know Officials Owned NVDA Stock |
| 3 AI Chip Stocks to Watch Beyond Nvidia Stock้อน | Trump Is Serious About a U.S. Government Stake in Nvidia. Earnings Are Still Driving NVDA Stock for Now, Not Washington. |
| ‘I Don’t Dispute That There Is Smuggling’: 5 Takeaways From Nvidia CEO Jensen Huang’s House Interview | Cathie Wood’s ARK Invest Sells Fintech Stock That Is Up 21% This Quarter, Trims NVDA, CRWD, PLTR Stakes |
| Maybe We'd Like to See These Guys Broken Up': Elizabeth Warren Takes Aim at Nvidia | Jensen Huang, Nvidia General Counsel Testimonies Show ‘Alarming Cluelessness’ Over China Threats’; Cathie Wood Trims NVDA Stake |
| Nvidia faces major governance and financial transparency risk | Jim Cramer Picks Micron Over SK Hynix — Analyst Sees NVDA And GOOG Driving 75% Of AI Memory Demand Next Year |
| Better AI Stock: Anthropic vs. Nvidia | Nvidia Stock Price Prediction: Could NVDA Reach $300 By 2028? |
| Lucid’s Deliveries Slipped. Gravity Gave Investors an Intriguing Silver Lining. | NVDA Rose 31% the Day Nvidia Reinstated Jensen Huang. Trump Says He ‘Made The Deal’ While Owning Up to $62 Million in Nvidia Stock. |

## 第 3 期采集对照（`ia collect-parity`，已删除）

> **第 6 期说明**：`ia collect-parity` 与它依赖的 `scripts/shadow/py_collect.py` 已随 Python 一并删除，下面保留当时的做法与结果作记录；与 Python 采集的对照现在只剩冻结的夹具（见本节末表）与第 3 期留下的影子运行（[go-shadow-run](go-shadow-run.md)，Python 一侧用 `--legacy-root`）。

第 0 期对照的是取数库本身；这一节对照的是整条采集链路写进数据库的行。同一组股票、同一个已收盘交易日、同一个采集时刻，Python（`facts.collect.collect_daily`，经 `scripts/shadow/py_collect.py`，业务代码不改）与 Go（`marketdata` 的采集服务）各写进一个新建的一次性库，逐表比对后删库。

```mermaid
flowchart LR
  N[同一组股票 · 交易日 · 采集时刻] --> PY[Python 采集] --> A[(p3_cmp_py)]
  N --> GO[Go 采集] --> B[(p3_cmp_go)]
  A & B --> C[collectparity 逐表比对] --> R[.local/parity/…/report.md]
```

```bash
cd backend
go run ./cmd/ia collect-parity --python <装好依赖的 python> --out ../.local/parity   # 默认样本 NVDA,AAPL,KO,ARM
go run ./cmd/ia collect-parity --session 2026-12-04 --tickers NVDA,KO --families bars,news
```

- 差异为 0 退出 0；有差异退出 1；跑不起来（地址不在范围、不是已收盘交易日、某一侧采集出错）退出 2。
- 只接受本机 55433 端口的一次性库服务器（`--server`）；自建 `p3_cmp_py`、`p3_cmp_go`（前缀随 `--server` 库名里的期号），结束时删掉；不读 `INVESTMENT_ASSISTANT_DATABASE_URL`。
- 设了 `SEC_USER_AGENT` / `FRED_API_KEY`（环境变量或仓库根的 `.env`）时自动把对应数据族纳入联网对照；没设时报告里标「只做了离线验证」。

比对规则：除下面几项外逐位相等。

| 项 | 规则 |
| --- | --- |
| `price_bars.adj_close` | 相对容差 5e-6（上面的办法 A），只此一列 |
| 时刻文本 | 同一时刻写成不同时区或精度算相等 |
| 资讯（`news_items`） | 第 0 期口径：标题与链接非空、发布时间可解析、条数不少于参照的一半，链接不重合只记录 |
| 运行记录（`data_fetch_runs`） | 不比 `run_id`、起止时间与 `detail` 里的 `elapsed_ms`；资讯族另不比写入条数与最新时间 |
| 各表 | 不比自增 id 与 `fetched_at`、`created_at` 一类时间戳列 |

两边都没取到不算通过：某只股票两边都没有日线、Nasdaq 两边都失败、Python 侧某族状态不是 `success`，都记为差异（多半是代理或限流，先查错误再重跑）。

### 结果（2026-12-07 联网一次，交易日 2026-12-04）

样本 AAPL、ARM、KO、NVDA；日线另含 SPY 与 13 只行业 ETF。**差异 0。**

| 来源 | 方式 | Python 行 | Go 行 | 差异 |
| --- | --- | --- | --- | --- |
| 日线 | 联网 | 5220 | 5220 | 0（每只 290 行，交易日集合相同） |
| 财报日（yfinance） | 联网 | 4 | 4 | 0 |
| 财报日（Nasdaq 备源） | 联网 | 4 | 4 | 0 |
| 资讯 | 联网 | 76 | 76 | 0（76 条链接全部相同） |
| 股票范围文件 | 本地文件 | 100 | 100 | 0 |
| 运行记录 | 联网 | 5 | 5 | 0 |

**只做了离线验证**（本次没有凭据，没有联网对照）：FRED 宏观序列、行业分类、SEC filing 列表、SEC filing 文本、SEC 财务事实。结论来自两类由 Python 录出的夹具（`go test ./internal/marketdata/...`，数据库用例要设 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`），夹具不能发现上游接口本身的变化。合并后在有凭据的机器上重跑一次本命令即可补上联网对照。

| 验的是什么 | 夹具 | 做法 |
| --- | --- | --- |
| 取数与归一化 | `backend/testdata/golden/adapters/` | 同一份上游应答，比较两边适配器交出的行；`sec_directory/` 另比较同一个 SEC 源上多个目标、多个数据族各自请求了什么、记了几次尝试 |
| 写库 | `backend/testdata/scenarios/collect.writes.json` | 同一套虚构的上游应答，两边各把九个数据族采进一个一次性 schema，三轮（第二轮改值，第三轮原样重复），逐表比较写下的行与 `data_fetch_runs` |
| 公告原文的哈希 | `backend/testdata/scenarios/collect.filing_texts.json` | 同一批固定路径的原文行，两边各写三次，逐位比较 `content_hash` 与 `revision` |

写库场景里不比自增 id、数据库自己填的时间与 `elapsed_ms`；公告原文的本地路径计入 `content_hash`，两边临时目录不同，所以 `collect.writes` 不比 `filings` 观察值的 `content_hash` 与 `revision`（行数与其余各列照比），这两列由 `collect.filing_texts` 比。时刻一律在 UTC 会话里读出：Python 写进 `data_fetch_runs` 的 `latest` 带它自己数据库会话的时区，Go 固定写 UTC，是同一时刻的两种写法。

`sec_text` 的代码表缓存与 Python 一致：每个目标从当前 SEC 源复制一份，带走已经取到的代码表（或取失败的记录），自己取到的不回写。所以同一次采集里前面跑过 `sec_filings` 时不再请求 `company_tickers.json`，单独采 `sec_text` 时每个目标各请求一次。
