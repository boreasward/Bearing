# go-yfinance 对照（v4 第 0 期闸门）

## 闸门结论

**（b）有对不上的项：日线的复权收盘价 `adj_close`。** NVDA、AAPL、KO 三只在 6 位小数上有大量日期不相等（ARM 完全一致）。其余全部一致：交易日集合、跳过日期、开高低收、成交量、拆股系数、财报日、资讯、异常种类，经本机代理可用。

差异不是 go-yfinance 或 Go 封装造成的：**Yahoo 返回的复权收盘价本身每次请求都在抖动，现有的 Python 生产链路紧接着请求两次，同样对不上自己**（见下一节）。按验收标准，比对没有放宽（没有加容差、没有删股票 / 日期 / 字段、没有把失败改成跳过），第 3 期的采集不应开工，等用户裁决。

| 项 | 结果 |
| --- | --- |
| 日线（AC-27） | **失败**，只有 `adj_close` 一个字段 |
| 财报日（AC-28） | 通过，10 只全部相同 |
| 资讯（AC-29） | 通过，10 只都取到且条数达标 |
| 异常（AC-30） | 通过，无效代码与空区间都是 `ErrEmpty` |
| 经代理（AC-31） | 可用；并发 4 取 10 只全部成功，429 次数 0 |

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

复现：连续执行两次 `python -m scripts.contracts.export_yahoo --output <临时目录>`，比较两份 `bars_KO.json`。

## 已尝试的修正

- 核对请求：两个库访问同一主机同一路径（`query2.finance.yahoo.com/v8/finance/chart`），区间按纽约 0 点换算、结束日加一天，不修复、不自动复权。
- 核对换算：两边都取浮点数的最短十进制串做银行家舍入；开高低收逐日相等，证明换算一致。
- 同一实现重复请求、缩短区间：抖动依旧（见上），因此换参数、补 crumb 或重试都消不掉。
- 没有改比对标准。

## 可选处理办法（需要用户决定）

| 办法 | 做法 | 代价 |
| --- | --- | --- |
| A（建议） | `adj_close` 改按相对容差比较（`|Go − Python| / Python ≤ 5e-6`，约为实测最大值 1.6e-6 的三倍），其余字段仍逐位相等 | 改闸门标准；复权价小于百万分之五的真实偏差会漏过 |
| B | `adj_close` 少比几位小数 | 舍入边界上仍会零星不等，闸门结果随机 |
| C | 不比 Yahoo 的复权收盘，由本地用收盘价和分红事件计算 | 结果确定，但口径与现在的 Python 不同，要另做对照 |
| D | 保持逐位相等 | 任何客户端（包括现在的 Python）都过不了，第 3 期无法开工 |

第 3 期设计采集时还要注意：同一天的 `adj_close` 每次取回都可能不同，不能用它判断「数据变了」（现在的 Python 判断拆股口径时就不看它）。

## 比对项

| 项（迁移设计 §6.5） | 比对与判定 | 本次 |
| --- | --- | --- |
| 日线 | NVDA（2024-06-10 拆股）、AAPL（2020-08-31 拆股）、KO（高分红）、ARM（2023-09-14 上市），2016-01-01 起；`HistoryParams{AutoAdjust: false, Actions: true, Repair: false}`；与 `normalize_history` 的产出逐日比较开高低收、复权收盘（6 位小数字符串）、成交量、拆股系数，交易日集合与跳过日期集合 | 仅 `adj_close` 不等 |
| 财报日 | 10 只（AAPL MSFT NVDA AMZN GOOGL META TSLA AVGO KO ARM）下一个财报日与 `earnings.fetch_next` 相同，含「没有」 | 相同 |
| 资讯 | 同 10 只：都不报错；每条标题与链接非空、发布时间为 UTC；参照非 0 时条数不少于参照的一半；链接不重合只记录 | 通过 |
| 异常 | `ZZZZNOTREAL` 与一个周末空区间返回的错误种类；429 的映射 | 都是 `ErrEmpty`；429 未遇到 |
| 网络 | 经 `HTTPS_PROXY`（`client.WithProxy`）可用；单只与并发 4 的耗时、是否限流 | 单只 3.8–6.0s（十年日线）；并发 12.6s，无限流 |

无效代码时 Yahoo 回 404，go-yfinance 报 `resource not found`；周末区间回一个没有任何行的结果、不报错，封装按 Python 的 `BarsUnavailable` 归为 `ErrEmpty`。本次对照没有遇到 429，`ErrRateLimited` 的映射只由离线测试覆盖（`TestErrorMapping`、`TestUnknownFailureIsExplainedByAProbe`）。

## 重跑

在仓库根目录，参照导出后尽快对照（复权价与资讯都随时间变化）。本机访问 Yahoo 走代理时两步都要设 `HTTPS_PROXY`；代理偶尔掉线，失败先查代理再怀疑库。

```bash
HTTPS_PROXY=http://127.0.0.1:1082 .venv/bin/python -m scripts.contracts.export_yahoo
cd backend
HTTPS_PROXY=http://127.0.0.1:1082 go test -tags live ./internal/marketdata/datasource/yahoo/... -v -count=1
HTTPS_PROXY=http://127.0.0.1:1082 go run ./cmd/ia yahoo-compare --diffs ../docs/operations/go-yfinance-parity-diffs.csv
```

**升级 go-yfinance 前必须重跑这三步**；yfinance 升级后也要重新导出参照。

## 已知差异与处理

| 差异 | 处理 |
| --- | --- |
| `adj_close` 抖动 | 见上，等用户裁决 |
| 连接失败（代理掉线）被 go-yfinance 报成鉴权错误或解析错误，搜索接口还丢掉状态码 | 封装对认不出种类的失败再发一次最小的搜索请求：连不上记 `ErrNetwork`，429 记 `ErrRateLimited`（`datasource/yahoo/errors.go`） |
| go-yfinance 把缺失的成交量报成 0；Python 跳过缺失值、保留真实的 0 | 无法区分，按 0 保留。本次 4 只股票两边都没有跳过日期，也没有成交量为 0 的日子 |
| 财报日按本机时区从时间戳取日期（两边都是） | 对照与参照要在同一时区的机器上跑；本次为 UTC+8 |
| GOOGL 资讯两边都是 0 条 | 过滤规则相同（`relatedTickers` 不含该代码即丢弃）；参照 0 条时只要求不报错 |
| 资讯的搜索结果会在几分钟内变化 | 只记录不判失败；`go test` 那次 NVDA 与参照没有相同链接（标题见下），几分钟后的 `yahoo-compare` 20 条全部相同 |

## 本次结果

时间（UTC，2026-12-06）：参照导出 02:47:32（日线截至 2026-12-04）；`go test -tags live` 约 02:52；Python 自比 02:53:54；`ia yahoo-compare` 02:54:46。版本：yfinance 1.7.0，go-yfinance v1.8.0。

`go test -tags live` 的结果：`TestParityBars` 失败（NVDA 1541 处、AAPL 2018 处、KO 2016 处，ARM 通过；全部是 `adj_close`，次数每次运行都不同），`TestParityEarnings`、`TestParityNews`、`TestErrorsLive` 通过。

`yahoo-compare` 那次运行的**全部差异**（5551 行：股票、日期、字段、Python 值、Go 值）在 [go-yfinance-parity-diffs.csv](go-yfinance-parity-diffs.csv)；下面每只列前 20 处。

### `ia yahoo-compare` 的输出（原样）

结论：未通过（日线）

运行时间：2026-12-06T02:54:47Z；代理：http://127.0.0.1:1082

#### 日线

| 股票 | Python 交易日 | Go 交易日 | Python 跳过 | Go 跳过 | 差异数 | 结果 | 区间 | 单只耗时 | 参照导出时间 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| NVDA | 2747 | 2747 | 0 | 0 | 1570 | 失败 | 2016-01-01..2026-12-04 | 6.0s | 2026-12-06T02:47:32+00:00 |
| AAPL | 2747 | 2747 | 0 | 0 | 1933 | 失败 | 2016-01-01..2026-12-04 | 4.5s | 2026-12-06T02:47:32+00:00 |
| KO | 2747 | 2747 | 0 | 0 | 2048 | 失败 | 2016-01-01..2026-12-04 | 4.1s | 2026-12-06T02:47:32+00:00 |
| ARM | 810 | 810 | 0 | 0 | 0 | 通过 | 2016-01-01..2026-12-04 | 3.8s | 2026-12-06T02:47:32+00:00 |

NVDA 的差异（共 1570 处，列出前 20 处）。按字段：adj_close 1570 处（最大绝对差 0.000046，最大相对差 1.6e-06）

| 股票 | 日期 | 字段 | Python | Go |
| --- | --- | --- | --- | --- |
| NVDA | 2016-01-12 | adj_close | 0.733277 | 0.733278 |
| NVDA | 2016-02-09 | adj_close | 0.619325 | 0.619326 |
| NVDA | 2016-03-02 | adj_close | 0.803252 | 0.803253 |
| NVDA | 2016-03-03 | adj_close | 0.796181 | 0.796180 |
| NVDA | 2016-03-23 | adj_close | 0.839586 | 0.839587 |
| NVDA | 2016-03-29 | adj_close | 0.862997 | 0.862996 |
| NVDA | 2016-04-08 | adj_close | 0.869581 | 0.869580 |
| NVDA | 2016-04-21 | adj_close | 0.887870 | 0.887869 |
| NVDA | 2016-04-29 | adj_close | 0.866410 | 0.866411 |
| NVDA | 2016-05-16 | adj_close | 1.028816 | 1.028817 |
| NVDA | 2016-05-18 | adj_close | 1.057348 | 1.057347 |
| NVDA | 2016-05-24 | adj_close | 1.108991 | 1.108990 |
| NVDA | 2016-05-31 | adj_close | 1.142240 | 1.142241 |
| NVDA | 2016-06-06 | adj_close | 1.130505 | 1.130506 |
| NVDA | 2016-06-07 | adj_close | 1.132705 | 1.132706 |
| NVDA | 2016-06-15 | adj_close | 1.157887 | 1.157888 |
| NVDA | 2016-06-16 | adj_close | 1.162533 | 1.162534 |
| NVDA | 2016-06-17 | adj_close | 1.142240 | 1.142241 |
| NVDA | 2016-06-20 | adj_close | 1.162777 | 1.162778 |
| NVDA | 2016-06-21 | adj_close | 1.155687 | 1.155688 |

AAPL 的差异（共 1933 处，列出前 20 处）。按字段：adj_close 1933 处（最大绝对差 0.000077，最大相对差 1.1e-06）

| 股票 | 日期 | 字段 | Python | Go |
| --- | --- | --- | --- | --- |
| AAPL | 2016-01-04 | adj_close | 23.670687 | 23.670692 |
| AAPL | 2016-01-05 | adj_close | 23.077524 | 23.077518 |
| AAPL | 2016-01-08 | adj_close | 21.785572 | 21.785576 |
| AAPL | 2016-01-11 | adj_close | 22.138327 | 22.138332 |
| AAPL | 2016-01-12 | adj_close | 22.459627 | 22.459631 |
| AAPL | 2016-01-13 | adj_close | 21.882187 | 21.882179 |
| AAPL | 2016-01-15 | adj_close | 21.823769 | 21.823763 |
| AAPL | 2016-01-19 | adj_close | 21.718174 | 21.718166 |
| AAPL | 2016-01-20 | adj_close | 21.747375 | 21.747372 |
| AAPL | 2016-01-21 | adj_close | 21.637285 | 21.637268 |
| AAPL | 2016-01-22 | adj_close | 22.787672 | 22.787670 |
| AAPL | 2016-01-25 | adj_close | 22.342793 | 22.342794 |
| AAPL | 2016-01-26 | adj_close | 22.466375 | 22.466373 |
| AAPL | 2016-01-27 | adj_close | 20.990179 | 20.990181 |
| AAPL | 2016-01-28 | adj_close | 21.140726 | 21.140720 |
| AAPL | 2016-01-29 | adj_close | 21.870947 | 21.870945 |
| AAPL | 2016-02-01 | adj_close | 21.666487 | 21.666491 |
| AAPL | 2016-02-03 | adj_close | 21.648512 | 21.648514 |
| AAPL | 2016-02-04 | adj_close | 21.822454 | 21.822456 |
| AAPL | 2016-02-05 | adj_close | 21.239628 | 21.239622 |

KO 的差异（共 2048 处，列出前 20 处）。按字段：adj_close 2048 处（最大绝对差 0.000029，最大相对差 9.3e-07）

| 股票 | 日期 | 字段 | Python | Go |
| --- | --- | --- | --- | --- |
| KO | 2016-01-04 | adj_close | 30.206917 | 30.206923 |
| KO | 2016-01-05 | adj_close | 30.313793 | 30.313784 |
| KO | 2016-01-06 | adj_close | 30.149927 | 30.149929 |
| KO | 2016-01-07 | adj_close | 29.651236 | 29.651220 |
| KO | 2016-01-11 | adj_close | 29.622740 | 29.622734 |
| KO | 2016-01-12 | adj_close | 30.007441 | 30.007446 |
| KO | 2016-01-13 | adj_close | 29.815079 | 29.815084 |
| KO | 2016-01-14 | adj_close | 29.836464 | 29.836460 |
| KO | 2016-01-15 | adj_close | 29.565752 | 29.565733 |
| KO | 2016-01-19 | adj_close | 29.864958 | 29.864950 |
| KO | 2016-01-20 | adj_close | 29.480246 | 29.480253 |
| KO | 2016-01-22 | adj_close | 29.964705 | 29.964701 |
| KO | 2016-01-25 | adj_close | 30.035938 | 30.035936 |
| KO | 2016-01-26 | adj_close | 29.978958 | 29.978945 |
| KO | 2016-01-27 | adj_close | 29.986071 | 29.986073 |
| KO | 2016-01-28 | adj_close | 30.328033 | 30.328032 |
| KO | 2016-02-01 | adj_close | 30.634377 | 30.634384 |
| KO | 2016-02-02 | adj_close | 30.235420 | 30.235416 |
| KO | 2016-02-03 | adj_close | 30.434910 | 30.434904 |
| KO | 2016-02-04 | adj_close | 30.299532 | 30.299536 |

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
| AAPL | 20 | 20 | 20 | 通过 |
| AMZN | 20 | 20 | 20 | 通过 |
| ARM | 17 | 17 | 17 | 通过 |
| AVGO | 20 | 20 | 20 | 通过 |
| GOOGL | 0 | 0 | 0 | 通过 |
| KO | 19 | 19 | 19 | 通过 |
| META | 20 | 20 | 20 | 通过 |
| MSFT | 20 | 20 | 19 | 通过 |
| NVDA | 20 | 20 | 20 | 通过 |
| TSLA | 20 | 20 | 20 | 通过 |

#### 并发

并发 4 取 10 只近一年日线：总耗时 12.6s，成功 10，429 次数：0

#### 异常

| 情形 | 请求 | 错误种类 | 结果 | 错误信息 |
| --- | --- | --- | --- | --- |
| 无效代码 | ZZZZNOTREAL 2026-11-29..2026-12-06 | ErrEmpty | 通过 | daily bars of ZZZZNOTREAL: yahoo: no data: failed to fetch history: resource not found |
| 空区间（周末） | NVDA 2024-06-08..2024-06-09 | ErrEmpty | 通过 | daily bars of NVDA 2024-06-08..2024-06-09: yahoo: no data |

### NVDA 资讯标题并列（`go test` 那次，没有相同链接）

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
