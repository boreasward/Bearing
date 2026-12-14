package repository_test

// Corporate actions: backup degradation, 2-strike withdrawal with replay protection, action review persistence
// separate from InitialGaps, incomplete pagination, date-shift protection, same-day revisions, and explicit cancel.

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
)

func divAction(n int, cash, currency string) security.Action {
	return security.Action{
		ExDate:           day(n),
		SplitFactor:      decimal.NewFromInt(1),
		CashDividend:     decimal.RequireFromString(cash),
		DividendCurrency: currency,
		RightsRatio:      decimal.Zero,
		Active:           true,
	}
}

func splitAction(n int, factor string) security.Action {
	return security.Action{
		ExDate:       day(n),
		SplitFactor:  decimal.RequireFromString(factor),
		CashDividend: decimal.Zero,
		RightsRatio:  decimal.Zero,
		Active:       true,
	}
}

func latestActionRow(t *testing.T, conn *gorm.DB, id security.ID, exDate time.Time) (active bool, rev int, found bool) {
	t.Helper()
	rows, err := conn.Raw(
		"SELECT active, revision FROM md_corporate_actions WHERE security_id = ? AND ex_date = ? ORDER BY revision DESC LIMIT 1",
		id.String(), exDate).Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.Scan(&active, &rev); err != nil {
			t.Fatal(err)
		}
		found = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return active, rev, found
}

func actionState(t *testing.T, conn *gorm.DB, id security.ID, exDate time.Time) security.Action {
	t.Helper()
	active, _, found := latestActionRow(t, conn, id, exDate)
	if !found {
		t.Fatalf("no md_corporate_actions row for %s on %s", id, exDate.Format(time.DateOnly))
	}
	return security.Action{ExDate: exDate, Active: active}
}

// A stored positive cash amount in the security's trading currency from a confirmed actual payment must survive a
// later response that only re-states the declared (non-trading) currency. A same-currency correction still revises.
func TestConfirmedTradingCashSurvivesDeclaredCurrencyRestatement(t *testing.T) {
	conn := open(t)
	hk := security.ID{Market: security.MarketHK, AssetType: security.AssetStock, Code: "00700.HK"}
	newBatch := func(h int, run, cash, currency string) model.Batch {
		b := fbatch(ft(h), run)
		b.Profile.ID = hk
		b.Profile.Exchange, b.Profile.Currency, b.Profile.Source = "HKEX", "HKD", "eastmoney"
		b.Source = "eastmoney"
		b.ConfirmedCash = map[time.Time]bool{day(3): true}
		b.Actions = []security.Action{divAction(3, cash, currency)}
		return b
	}
	assert := func(h int, currency, cash string, rev int) {
		t.Helper()
		_, acts := history(t, conn, hk, ft(h))
		if len(acts) != 1 {
			t.Fatalf("cutoff %s: %d actions", ft(h), len(acts))
		}
		if acts[0].DividendCurrency != currency || !acts[0].CashDividend.Equal(d(cash)) {
			t.Fatalf("stored %v %v, want %s %s", acts[0].DividendCurrency, acts[0].CashDividend, currency, cash)
		}
		_, r, _ := latestActionRow(t, conn, hk, day(3))
		eq(t, r, rev)
	}
	// CNY-only arrives first with nothing stored: it inserts as the declared amount.
	eq(t, store(t, conn, newBatch(9, "r1", "1", "CNY")).Actions, 1)
	assert(10, "CNY", "1", 1)
	// A confirmed actual payment in the trading currency revises the declared amount.
	eq(t, store(t, conn, newBatch(10, "r2", "1.08", "HKD")).Actions, 1)
	assert(11, "HKD", "1.08", 2)
	// A later response that only re-states the declared currency never downgrades the confirmed payment.
	eq(t, store(t, conn, newBatch(11, "r3", "1", "CNY")).Actions, 0)
	assert(12, "HKD", "1.08", 2)
	// A correction in the same trading currency still revises.
	eq(t, store(t, conn, newBatch(12, "r4", "1.10", "HKD")).Actions, 1)
	assert(13, "HKD", "1.10", 3)
}

// A partial revision that only restates the declared currency keeps the confirmed amount, currency, note and
// revision; a complete primary day over the same date still applies full stock corrections while carrying the
// confirmed cash forward, and a complete day with a same-currency cash correction revises normally.
func TestConfirmedTradingCashRestatementContrastPaths(t *testing.T) {
	hk := security.ID{Market: security.MarketHK, AssetType: security.AssetStock, Code: "00700.HK"}
	newBatch := func(h int, run string, a security.Action, note string, complete bool) model.Batch {
		b := fbatch(ft(h), run)
		b.Profile.ID = hk
		b.Profile.Exchange, b.Profile.Currency, b.Profile.Source = "HKEX", "HKD", "eastmoney"
		b.Source = "eastmoney"
		b.ConfirmedCash = map[time.Time]bool{day(3): true}
		b.Actions = []security.Action{a}
		b.ActionsComplete = complete
		if note != "" {
			b.ActionNotes = map[string]string{"2026-12-03": note}
		}
		return b
	}
	actionRow := func(t *testing.T, conn *gorm.DB) (security.Action, int, string) {
		t.Helper()
		_, acts := history(t, conn, hk, ft(20))
		if len(acts) != 1 {
			t.Fatalf("got %d actions, want 1", len(acts))
		}
		_, r, _ := latestActionRow(t, conn, hk, day(3))
		return acts[0], r, column(t, conn, "SELECT COALESCE(raw_note, '') FROM md_corporate_actions WHERE ex_date = '2026-12-03' ORDER BY revision DESC LIMIT 1")
	}

	t.Run("partial restatement keeps amount currency and note", func(t *testing.T) {
		conn := open(t)
		seed := newBatch(9, "r1", divAction(3, "1.08", "HKD"), "实发 1.08 港元", false)
		seed.ConfirmedCash = map[time.Time]bool{day(3): true}
		store(t, conn, seed)
		// The declared-only restatement arrives with its own different note; nothing about the stored row may change.
		restatement := newBatch(10, "r2", divAction(3, "1", "CNY"), "宣派 1 元", false)
		eq(t, store(t, conn, restatement).Actions, 0)
		got, rev, rawNote := actionRow(t, conn)
		if !got.CashDividend.Equal(d("1.08")) || got.DividendCurrency != "HKD" || rev != 1 || rawNote != "实发 1.08 港元" {
			t.Fatalf("restatement changed the stored row: %v rev %d note %q", got, rev, rawNote)
		}
	})

	t.Run("complete day applies stock correction and carries confirmed cash", func(t *testing.T) {
		conn := open(t)
		seed := newBatch(9, "r1", divAction(3, "1.08", "HKD"), "实发 1.08 港元", false)
		store(t, conn, seed)
		// A complete primary day without ConfirmedCash restates the declared CNY cash under a different foreign note but
		// corrects the split 1→2: the stock part must land, the confirmed HKD payment and its own note must carry
		// forward (the foreign note must not collide), and review clearing stays intact.
		full := newBatch(10, "r2", func() security.Action {
			a := splitAction(3, "2")
			a.CashDividend, a.DividendCurrency = d("1"), "CNY"
			return a
		}(), "宣派 1 元人民币", true)
		full.ConfirmedCash = nil
		eq(t, store(t, conn, full).Actions, 1)
		got, rev, rawNote := actionRow(t, conn)
		if got.SplitFactor.Equal(d("2")) == false || !got.CashDividend.Equal(d("1.08")) || got.DividendCurrency != "HKD" || rev != 2 {
			t.Fatalf("complete day dropped the split or the confirmed cash: %v rev %d", got, rev)
		}
		if rawNote != "实发 1.08 港元" {
			t.Fatalf("foreign note replaced the payment note: %q", rawNote)
		}
		p := must[*model.Profile](t)(repository.LoadProfile(conn, hk))
		if len(p.ActionReviews) != 0 {
			t.Fatalf("complete day must clear reviews: %+v", p.ActionReviews)
		}
	})

	t.Run("complete day with zero stored cash accepts the declared update", func(t *testing.T) {
		conn := open(t)
		// prev.Cash = 0 declared in HKD (a pure split with no actual payment): a foreign-currency declared amount may
		// update freely — zero cash alone never grants trading-currency priority.
		zero := splitAction(3, "2")
		zero.CashDividend, zero.DividendCurrency = d("0"), "HKD"
		store(t, conn, newBatch(9, "r1", zero, "", false))
		full := newBatch(10, "r2", divAction(3, "1", "CNY"), "宣派 1 元", true)
		full.ConfirmedCash = nil
		eq(t, store(t, conn, full).Actions, 1)
		got, rev, rawNote := actionRow(t, conn)
		if !got.CashDividend.Equal(d("1")) || got.DividendCurrency != "CNY" || rev != 2 || rawNote != "宣派 1 元" {
			t.Fatalf("zero-cash row was protected: %v rev %d note %q", got, rev, rawNote)
		}
	})

	t.Run("complete day with same currency cash correction revises", func(t *testing.T) {
		conn := open(t)
		store(t, conn, newBatch(9, "r1", divAction(3, "1.08", "HKD"), "", false))
		full := newBatch(10, "r2", divAction(3, "1.10", "HKD"), "", true)
		eq(t, store(t, conn, full).Actions, 1)
		got, rev, _ := actionRow(t, conn)
		if !got.CashDividend.Equal(d("1.10")) || got.DividendCurrency != "HKD" || rev != 2 {
			t.Fatalf("same-currency full-day correction did not revise: %v rev %d", got, rev)
		}
	})

	t.Run("backup response never overwrites", func(t *testing.T) {
		conn := open(t)
		store(t, conn, newBatch(9, "r1", divAction(3, "1.08", "HKD"), "", false))
		backup := newBatch(10, "r2", divAction(3, "1", "CNY"), "", true)
		backup.IsBackup = true
		eq(t, store(t, conn, backup).Actions, 0)
		got, rev, _ := actionRow(t, conn)
		if !got.CashDividend.Equal(d("1.08")) || got.DividendCurrency != "HKD" || rev != 1 {
			t.Fatalf("backup changed the stored row: %v rev %d", got, rev)
		}
	})
}

func TestActionWithdrawal(t *testing.T) {
	conn := open(t)

	// Initial primary fetch establishes an active dividend on day 3 and completes initial window 1..5.
	seed := fbatch(ft(9), "r1", fbar(1, "100"), fbar(2, "100"), fbar(3, "100"), fbar(4, "100"), fbar(5, "100"))
	seed.Profile.InitialStart, seed.Profile.InitialEnd = dp(1), dp(5)
	seed.Actions = []security.Action{divAction(3, "0.50", "USD")}
	seed.ActionsComplete = true
	receipt := store(t, conn, seed)
	if receipt.Actions != 1 {
		t.Fatalf("seed actions = %d, want 1", receipt.Actions)
	}
	eq(t, receipt.Progress.InitialStatus, "complete")

	// 1. Backup missing the action: never withdraws and records no review.
	backup := fbatch(ft(10), "r2", fbar(3, "100"))
	backup.Source = security.VendorTiingo
	backup.IsBackup = true
	backup.ActionsComplete = true
	store(t, conn, backup)
	afterBackup := actionState(t, conn, aapl, day(3))
	p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if len(p.ActionReviews) != 0 {
		t.Fatalf("backup must not create action review: %+v", p.ActionReviews)
	}

	// 2. First primary fetch missing day 3: stays active and records one ActionReview separate from InitialGaps.
	firstMiss := fbatch(ft(11), "r3", fbar(3, "100"))
	firstMiss.ActionsComplete = true
	store(t, conn, firstMiss)
	afterFirst := actionState(t, conn, aapl, day(3))
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if len(p.ActionReviews) != 1 {
		t.Fatalf("want 1 action review after first miss, got %+v", p.ActionReviews)
	}
	if !p.ActionReviews[0].ExDate.Equal(day(3)) || p.ActionReviews[0].Source != security.VendorYFinance ||
		p.ActionReviews[0].FirstMissingRun != "r3" || p.ActionReviews[0].Revision != 1 {
		t.Fatalf("unexpected review: %+v", p.ActionReviews[0])
	}
	// ActionReview must NOT leak into Progress.InitialGaps or regress InitialStatus.
	eq(t, gapText(p.InitialGaps), "")
	eq(t, p.InitialStatus, "complete")

	// 3. Replay of the same run_id ("r3"): does NOT count as a second confirmation.
	replay := fbatch(ft(12), "r3", fbar(3, "100"))
	replay.ActionsComplete = true
	store(t, conn, replay)
	afterReplay := actionState(t, conn, aapl, day(3))
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if len(p.ActionReviews) != 1 {
		t.Fatalf("replay must keep 1 review, got %+v", p.ActionReviews)
	}

	// 4. Second independent primary fetch ("r4") covering day 3: withdraws with revision 2 and clears review.
	secondMiss := fbatch(ft(13), "r4", fbar(3, "100"))
	secondMiss.ActionsComplete = true
	receipt = store(t, conn, secondMiss)
	if receipt.Actions != 1 {
		t.Fatalf("withdrawal receipt.Actions = %d, want 1", receipt.Actions)
	}
	afterSecond := actionState(t, conn, aapl, day(3))

	if !afterBackup.Active || !afterFirst.Active || !afterReplay.Active || afterSecond.Active {
		t.Fatal("withdrawal")
	}

	// Review is cleared after withdrawal; point-in-time reads honor cutoff.
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if len(p.ActionReviews) != 0 {
		t.Fatalf("review must clear after withdrawal: %+v", p.ActionReviews)
	}
	_, oldActs := history(t, conn, aapl, ft(12))
	if len(oldActs) != 1 || !oldActs[0].Active || !oldActs[0].CashDividend.Equal(d("0.50")) {
		t.Fatalf("old cutoff should still see active dividend: %+v", oldActs)
	}
	_, newActs := history(t, conn, aapl, ft(13))
	if len(newActs) != 0 {
		t.Fatalf("new cutoff must filter out withdrawn action: %+v", newActs)
	}

	// Action reappearing after a first miss clears the pending ActionReview without withdrawing.
	reseed := fbatch(ft(14), "r5", fbar(4, "100"))
	reseed.Actions = []security.Action{divAction(4, "0.25", "USD")}
	reseed.ActionsComplete = true
	store(t, conn, reseed)

	missOnce := fbatch(ft(15), "r6", fbar(4, "100"))
	missOnce.ActionsComplete = true
	store(t, conn, missOnce)
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if len(p.ActionReviews) != 1 {
		t.Fatalf("expected review for day 4, got %+v", p.ActionReviews)
	}

	reappear := fbatch(ft(16), "r7", fbar(4, "100"))
	reappear.Actions = []security.Action{divAction(4, "0.25", "USD")}
	reappear.ActionsComplete = true
	receipt = store(t, conn, reappear)
	if receipt.Actions != 0 {
		t.Fatalf("unchanged reappearing action must not append revision: %+v", receipt)
	}
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if len(p.ActionReviews) != 0 {
		t.Fatalf("reappearing action must clear review: %+v", p.ActionReviews)
	}
}

func TestActionWithdrawalAfterPrimaryConfirmsCoexistence(t *testing.T) {
	for _, change := range []struct {
		name      string
		cash      string
		firstHour int
	}{
		{name: "unchanged historical dividend", cash: "1.00", firstHour: 11},
		{name: "subsequently revised dividend", cash: "1.10", firstHour: 11},
		{name: "same timestamp revised dividend", cash: "1.10", firstHour: 10},
	} {
		t.Run(change.name, func(t *testing.T) {
			conn := open(t)
			current := divAction(18, "1.00", "USD")
			historical := divAction(3, "1.00", "USD")
			currentDay := security.Span{Start: current.ExDate, End: current.ExDate}
			bothDays := security.Span{Start: historical.ExDate, End: current.ExDate}
			seed := fbatch(ft(9), "seed")
			seed.Span, seed.ActionsComplete, seed.Actions = currentDay, true, []security.Action{current}
			eq(t, store(t, conn, seed).Actions, 1)

			both := fbatch(ft(10), "both-confirmed")
			both.Span, both.ActionsComplete, both.Actions = bothDays, true, []security.Action{historical, current}
			eq(t, store(t, conn, both).Actions, 1)
			active, rev, _ := latestActionRow(t, conn, aapl, current.ExDate)
			eq(t, active, true)
			eq(t, rev, 1)

			first := fbatch(ft(change.firstHour), "first-miss")
			historical.CashDividend = d(change.cash)
			first.Span, first.ActionsComplete, first.Actions = bothDays, true, []security.Action{historical}
			store(t, conn, first)
			p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
			if len(p.ActionReviews) != 1 {
				t.Fatalf("expected a persisted review for the current ex-date, got %+v", p.ActionReviews)
			}
			r := p.ActionReviews[0]
			eq(t, r.ExDate, current.ExDate)
			eq(t, r.FirstMissingRun, "first-miss")
			eq(t, len(p.InitialGaps), 0)
			times := make(map[string]time.Time)
			for _, mark := range p.CoverageWatermarks {
				if !current.ExDate.Before(mark.Span.Start) && !current.ExDate.After(mark.Span.End) {
					times[mark.Kind] = mark.ConfirmedAt
				}
			}
			eq(t, times["action_presence"], ft(10))
			eq(t, times[security.GapActions], ft(change.firstHour))

			second := fbatch(ft(12), "second-miss")
			second.Span, second.ActionsComplete = currentDay, true
			if change.cash == "1.00" {
				eq(t, r.Reason, "missing_once")
				eq(t, len(r.CandidateDates), 0)
				eq(t, store(t, conn, second).Actions, 1)
				active, rev, _ = latestActionRow(t, conn, aapl, current.ExDate)
				eq(t, active, false)
				eq(t, rev, 2)
				active, rev, _ = latestActionRow(t, conn, aapl, historical.ExDate)
				eq(t, active, true)
				eq(t, rev, 1)
				p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
				eq(t, len(p.ActionReviews), 0)
				return
			}
			eq(t, r.Reason, "date_shift")
			eq(t, r.CandidateDates, []time.Time{historical.ExDate})
			eq(t, store(t, conn, second).Actions, 0)
			active, rev, _ = latestActionRow(t, conn, aapl, current.ExDate)
			eq(t, active, true)
			eq(t, rev, 1)
		})
	}
}

func TestActionWithdrawalOverlappingObservations(t *testing.T) {
	for _, confirmAll := range []bool{false, true} {
		name := "overlap alone leaves a candidate"
		if confirmAll {
			name = "joint confirmation without a new revision survives reload"
		}
		t.Run(name, func(t *testing.T) {
			conn := open(t)
			a, b, c := divAction(3, "1", "USD"), divAction(10, "1", "USD"), divAction(18, "1", "USD")
			observe := func(run string, actions ...security.Action) model.Receipt {
				t.Helper()
				batch := fbatch(ft(10), run)
				batch.Span = security.Span{Start: actions[0].ExDate, End: actions[len(actions)-1].ExDate}
				batch.ActionsComplete, batch.Actions = true, actions
				return store(t, conn, batch)
			}
			eq(t, observe("left", a, b).Actions, 2)
			eq(t, observe("right", b, c).Actions, 1)
			if confirmAll {
				eq(t, observe("joint", a, b, c).Actions, 0)
				eq(t, observe("joint", a, b, c).Profiles, 0)
			}
			first := fbatch(ft(11), "first-miss")
			first.Span, first.ActionsComplete = security.Span{Start: a.ExDate, End: a.ExDate}, true
			store(t, conn, first)
			p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
			if len(p.ActionReviews) != 1 {
				t.Fatalf("expected one review, got %+v", p.ActionReviews)
			}
			r := p.ActionReviews[0]
			eq(t, r.ExDate, a.ExDate)
			second := fbatch(ft(12), "second-miss")
			second.Span, second.ActionsComplete = first.Span, true
			if confirmAll {
				eq(t, r.Reason, "missing_once")
				eq(t, len(r.CandidateDates), 0)
				eq(t, store(t, conn, second).Actions, 1)
			} else {
				eq(t, r.Reason, "date_shift")
				eq(t, r.CandidateDates, []time.Time{c.ExDate})
				eq(t, store(t, conn, second).Actions, 0)
			}
		})
	}
}

func TestActionCorrectionDateShift(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		split      bool
		sameTime   bool
		movedFirst bool
	}{
		{name: "15-day date shift in the same query"},
		{name: "15-day date shift across separate queries", split: true},
		{name: "same timestamp new candidate in first miss", sameTime: true},
		{name: "same timestamp candidate before review", sameTime: true, split: true, movedFirst: true},
		{name: "same timestamp candidate after review", sameTime: true, split: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			conn := open(t)
			const oldDay, movedDay = 3, 18
			oldDate := security.Span{Start: day(oldDay), End: day(oldDay)}
			seed := fbatch(ft(9), "seed")
			seed.Span, seed.ActionsComplete = oldDate, true
			seed.Actions = []security.Action{divAction(oldDay, "1.00", "USD")}
			store(t, conn, seed)
			movedHour := 11
			if scenario.sameTime {
				confirm := fbatch(ft(10), "confirm-original")
				confirm.Span, confirm.ActionsComplete, confirm.Actions = oldDate, true, seed.Actions
				eq(t, store(t, conn, confirm).Actions, 0)
				movedHour = 10
			}

			first := fbatch(ft(10), "first-miss")
			first.Span, first.ActionsComplete = oldDate, true
			moved := divAction(movedDay, "1.00", "USD")
			if scenario.split {
				next := fbatch(ft(movedHour), "moved-date-only")
				next.Span = security.Span{Start: day(movedDay), End: day(movedDay)}
				next.Actions, next.ActionsComplete = []security.Action{moved}, true
				if scenario.movedFirst {
					store(t, conn, next)
					store(t, conn, first)
				} else {
					store(t, conn, first)
					store(t, conn, next)
				}
			} else {
				first.Span.End = day(movedDay)
				first.Actions = []security.Action{moved}
				store(t, conn, first)
			}

			assertReview := func() {
				t.Helper()
				p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
				if len(p.ActionReviews) != 1 {
					t.Errorf("expected one persisted review, got %+v", p.ActionReviews)
					return
				}
				r := p.ActionReviews[0]
				if !r.ExDate.Equal(day(oldDay)) || r.FirstMissingRun != "first-miss" || r.Reason != "date_shift" ||
					len(r.CandidateDates) != 1 || !r.CandidateDates[0].Equal(day(movedDay)) {
					t.Errorf("expected persisted candidate and original strike, got %+v", r)
				}
			}
			assertReview()
			second := fbatch(ft(12), "second-miss")
			second.Span, second.ActionsComplete = oldDate, true
			eq(t, store(t, conn, second).Actions, 0)
			assertReview()
			active, revision, _ := latestActionRow(t, conn, aapl, day(oldDay))
			eq(t, active, true)
			eq(t, revision, 1)
		})
	}
}

func TestActionCorrection(t *testing.T) {
	t.Run("unchanged historical dividend allows withdrawal", func(t *testing.T) {
		conn := open(t)
		historical := divAction(3, "1.00", "USD")
		seed := fbatch(ft(8), "historical")
		seed.Actions, seed.ActionsComplete = []security.Action{historical}, true
		store(t, conn, seed)

		const missingDay = 18
		seed = fbatch(ft(9), "current")
		seed.Span = security.Span{Start: day(missingDay), End: day(missingDay)}
		seed.Actions, seed.ActionsComplete = []security.Action{divAction(missingDay, "1.00", "USD")}, true
		store(t, conn, seed)

		first := fbatch(ft(10), "first-miss")
		first.Span = security.Span{Start: historical.ExDate, End: day(missingDay)}
		first.Actions, first.ActionsComplete = []security.Action{historical}, true
		eq(t, store(t, conn, first).Actions, 0)
		p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
		if len(p.ActionReviews) != 1 || p.ActionReviews[0].Reason != "missing_once" || len(p.ActionReviews[0].CandidateDates) != 0 {
			t.Fatalf("historical dividend should leave an ordinary first miss, got %+v", p.ActionReviews)
		}

		second := fbatch(ft(11), "second-miss")
		second.Span, second.ActionsComplete = seed.Span, true
		eq(t, store(t, conn, second).Actions, 1)
		active, revision, _ := latestActionRow(t, conn, aapl, day(missingDay))
		eq(t, active, false)
		eq(t, revision, 2)
		active, revision, _ = latestActionRow(t, conn, aapl, historical.ExDate)
		eq(t, active, true)
		eq(t, revision, 1)
	})

	t.Run("migration evidence across separate queries", func(t *testing.T) {
		conn := open(t)
		seed := fbatch(ft(9), "seed")
		seed.Actions, seed.ActionsComplete = []security.Action{divAction(3, "1", "USD")}, true
		store(t, conn, seed)

		miss := fbatch(ft(10), "first-miss")
		miss.Span, miss.ActionsComplete = security.Span{Start: day(3), End: day(3)}, true
		store(t, conn, miss)
		moved := fbatch(ft(11), "other-day")
		moved.Span, moved.ActionsComplete = security.Span{Start: day(4), End: day(4)}, true
		moved.Actions = []security.Action{divAction(4, "1", "USD")}
		store(t, conn, moved)
		assertReview := func() {
			t.Helper()
			p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
			if len(p.ActionReviews) != 1 || p.ActionReviews[0].FirstMissingRun != "first-miss" ||
				len(p.ActionReviews[0].CandidateDates) != 1 || !p.ActionReviews[0].CandidateDates[0].Equal(day(4)) {
				t.Errorf("expected original strike and candidate evidence, got %+v", p.ActionReviews)
			}
		}
		assertReview()
		miss.FetchedAt, miss.Profile.FetchedAt, miss.RunID = ft(12), ft(12), "second-miss"
		eq(t, store(t, conn, miss).Actions, 0)
		assertReview()
		active, revision, _ := latestActionRow(t, conn, aapl, day(3))
		eq(t, active, true)
		eq(t, revision, 1)
	})

	t.Run("partial primary day preserves verified components and review", func(t *testing.T) {
		conn := open(t)
		seed := fbatch(ft(9), "seed")
		action := divAction(3, "0.50", "USD")
		action.SplitFactor, action.RightsRatio, action.RightsPrice = d("2"), d("0.1"), dec("20")
		seed.Actions, seed.ActionsComplete = []security.Action{action}, true
		store(t, conn, seed)
		miss := fbatch(ft(10), "first-miss")
		miss.ActionsComplete = true
		store(t, conn, miss)

		for _, partial := range []model.Batch{fbatch(ft(11), "incomplete"), fbatch(ft(12), "gap-at-ex-date")} {
			partial.Actions = []security.Action{splitAction(3, "2")}
			if partial.RunID == "gap-at-ex-date" {
				partial.ActionsComplete = true
				partial.Gaps = []security.Gap{{Span: security.Span{Start: day(3), End: day(3)}, Kind: security.GapActions}}
			}
			eq(t, store(t, conn, partial).Actions, 0)
		}
		_, acts := history(t, conn, aapl, ft(12))
		if len(acts) != 1 {
			t.Fatalf("got %d actions, want 1", len(acts))
		}
		if !acts[0].CashDividend.Equal(d("0.50")) || !acts[0].RightsRatio.Equal(d("0.1")) ||
			acts[0].RightsPrice == nil || !acts[0].RightsPrice.Equal(d("20")) {
			t.Errorf("verified event was degraded: %+v", acts)
		}
		_, revision, _ := latestActionRow(t, conn, aapl, day(3))
		eq(t, revision, 1)
		p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
		if len(p.ActionReviews) != 1 || p.ActionReviews[0].FirstMissingRun != "first-miss" {
			t.Fatalf("incomplete recheck changed the review: %+v", p.ActionReviews)
		}
	})
	t.Run("incomplete pagination and backup skip vs supplement", func(t *testing.T) {
		conn := open(t)
		seed := fbatch(ft(9), "r1", fbar(1, "100"))
		seed.Actions = []security.Action{{
			ExDate:           day(3),
			SplitFactor:      decimal.NewFromInt(2),
			CashDividend:     d("0.50"),
			DividendCurrency: "USD",
			RightsRatio:      d("0.1"),
			RightsPrice:      dec("50"),
			Active:           true,
		}}
		seed.ActionNotes = map[string]string{"2026-12-03": "2-for-1 + div + rights"}
		seed.ActionsComplete = true
		store(t, conn, seed)

		// Incomplete primary pagination (ActionsComplete = false): must NOT withdraw or create review.
		incomplete := fbatch(ft(10), "r2", fbar(1, "100"))
		incomplete.ActionsComplete = false
		store(t, conn, incomplete)
		incomplete2 := fbatch(ft(11), "r3", fbar(1, "100"))
		incomplete2.ActionsComplete = false
		store(t, conn, incomplete2)
		active, rev, _ := latestActionRow(t, conn, aapl, day(3))
		if !active || rev != 1 {
			t.Fatalf("incomplete pagination changed action: active=%v rev=%d", active, rev)
		}
		p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
		if len(p.ActionReviews) != 0 {
			t.Fatalf("incomplete pagination created review: %+v", p.ActionReviews)
		}

		// Incomplete backup (ActionsComplete = false): skips actions altogether (even if actions slice were non-empty).
		incBackup := fbatch(ft(12), "r4", fbar(1, "100"))
		incBackup.Source = security.VendorTiingo
		incBackup.IsBackup = true
		incBackup.ActionsComplete = false
		incBackup.Actions = []security.Action{divAction(4, "0.30", "USD")}
		if r := store(t, conn, incBackup); r.Actions != 0 {
			t.Fatalf("incomplete backup must skip actions: %+v", r)
		}

		// Complete backup: supplements a missing date (day 4), and does NOT erase primary fields on day 3.
		compBackup := fbatch(ft(13), "r5", fbar(1, "100"))
		compBackup.Source = security.VendorTiingo
		compBackup.IsBackup = true
		compBackup.ActionsComplete = true
		compBackup.Actions = []security.Action{
			splitAction(3, "2"), // backup lacks dividend and rights on day 3
			divAction(4, "0.30", "USD"),
		}
		if r := store(t, conn, compBackup); r.Actions != 1 {
			t.Fatalf("complete backup should only add day 4, got receipt %+v", r)
		}
		_, acts := history(t, conn, aapl, ft(14))
		if len(acts) != 2 {
			t.Fatalf("got %d actions after backup supplement, want 2", len(acts))
		}
		if !acts[0].CashDividend.Equal(d("0.50")) || !acts[0].RightsRatio.Equal(d("0.1")) ||
			!acts[1].ExDate.Equal(day(4)) || !acts[1].CashDividend.Equal(d("0.30")) {
			t.Fatalf("unexpected actions after backup supplement: %+v", acts)
		}
		eq(t, column(t, conn, "SELECT raw_note FROM md_corporate_actions WHERE ex_date = '2026-12-03' ORDER BY revision DESC LIMIT 1"),
			"2-for-1 + div + rights")
	})

	t.Run("same-day revision", func(t *testing.T) {
		conn := open(t)
		seed := fbatch(ft(9), "r1", fbar(1, "100"))
		seed.Actions = []security.Action{divAction(3, "0.50", "USD")}
		seed.ActionsComplete = true
		store(t, conn, seed)

		// Unchanged repeat appends nothing.
		repeat := fbatch(ft(10), "r2", fbar(1, "100"))
		repeat.Actions = []security.Action{divAction(3, "0.50", "USD")}
		repeat.ActionsComplete = true
		if r := store(t, conn, repeat); r.Actions != 0 {
			t.Fatalf("repeat appended action: %+v", r)
		}

		// Same-day economic revision appends revision 2.
		revised := fbatch(ft(12), "r3", fbar(1, "100"))
		revised.Actions = []security.Action{divAction(3, "0.60", "USD")}
		revised.ActionsComplete = true
		if r := store(t, conn, revised); r.Actions != 1 {
			t.Fatalf("revision receipt %+v", r)
		}
		_, before := history(t, conn, aapl, ft(11))
		_, after := history(t, conn, aapl, ft(13))
		if len(before) != 1 || !before[0].CashDividend.Equal(d("0.50")) {
			t.Fatalf("before cutoff: %+v", before)
		}
		if len(after) != 1 || !after[0].CashDividend.Equal(d("0.60")) || !after[0].Active {
			t.Fatalf("after cutoff: %+v", after)
		}
	})

	t.Run("date shift preserves evidence and forbids auto-withdrawal", func(t *testing.T) {
		conn := open(t)
		seed := fbatch(ft(9), "r1", fbar(1, "100"))
		seed.Span = security.Span{Start: day(1), End: day(10)}
		seed.Actions = []security.Action{divAction(3, "1.00", "USD")}
		seed.ActionsComplete = true
		store(t, conn, seed)

		// First run where day 3 disappears and day 4 appears with same dividend (date shift).
		shift1 := fbatch(ft(10), "r2", fbar(1, "100"))
		shift1.Span = security.Span{Start: day(1), End: day(10)}
		shift1.Actions = []security.Action{divAction(4, "1.00", "USD")}
		shift1.ActionsComplete = true
		store(t, conn, shift1)

		// Second independent run still showing day 4 and missing day 3: must STILL not auto-withdraw day 3.
		shift2 := fbatch(ft(11), "r3", fbar(1, "100"))
		shift2.Span = security.Span{Start: day(1), End: day(10)}
		shift2.Actions = []security.Action{divAction(4, "1.00", "USD")}
		shift2.ActionsComplete = true
		store(t, conn, shift2)

		active3, rev3, _ := latestActionRow(t, conn, aapl, day(3))
		active4, rev4, _ := latestActionRow(t, conn, aapl, day(4))
		if !active3 || rev3 != 1 || !active4 || rev4 != 1 {
			t.Fatalf("date shift must preserve both days without auto-withdrawal: day3=(%v,r%d) day4=(%v,r%d)",
				active3, rev3, active4, rev4)
		}
		// Later rechecks of just the old date must keep the migration evidence.
		narrow := fbatch(ft(12), "r4")
		narrow.Span = security.Span{Start: day(3), End: day(3)}
		narrow.ActionsComplete = true
		store(t, conn, narrow)
		narrow.FetchedAt, narrow.Profile.FetchedAt, narrow.RunID = ft(13), ft(13), "r5"
		store(t, conn, narrow)
		if active, revision, _ := latestActionRow(t, conn, aapl, day(3)); !active || revision != 1 {
			t.Fatalf("narrow rechecks withdrew a possible date shift: active=%v revision=%d", active, revision)
		}
		p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
		if len(p.ActionReviews) != 1 || !p.ActionReviews[0].ExDate.Equal(day(3)) || len(p.ActionReviews[0].CandidateDates) != 1 ||
			!p.ActionReviews[0].CandidateDates[0].Equal(day(4)) {
			t.Fatalf("date shift must record review with candidate evidence: %+v", p.ActionReviews)
		}
	})

	t.Run("explicit primary cancellation withdraws immediately while non-original source cannot", func(t *testing.T) {
		conn := open(t)
		seed := fbatch(ft(9), "r1", fbar(1, "100"))
		seed.Actions = []security.Action{divAction(3, "0.80", "USD")}
		seed.ActionsComplete = true
		store(t, conn, seed)

		// Backup or another source attempting explicit cancel is refused / ignored.
		otherCancel := fbatch(ft(10), "r2", fbar(1, "100"))
		otherCancel.Source = security.VendorTiingo
		otherCancel.IsBackup = true
		otherCancel.Actions = []security.Action{{
			ExDate:           day(3),
			SplitFactor:      decimal.NewFromInt(1),
			CashDividend:     d("0.80"),
			DividendCurrency: "USD",
			RightsRatio:      decimal.Zero,
			Active:           false,
		}}
		otherCancel.ActionsComplete = true
		store(t, conn, otherCancel)
		if a, _, _ := latestActionRow(t, conn, aapl, day(3)); !a {
			t.Fatal("backup source must never cancel a primary action")
		}

		// Original primary source explicitly cancelling withdraws immediately in one call.
		cancel := fbatch(ft(11), "r3", fbar(1, "100"))
		cancel.Actions = []security.Action{{
			ExDate:           day(3),
			SplitFactor:      decimal.NewFromInt(1),
			CashDividend:     d("0.80"),
			DividendCurrency: "USD",
			RightsRatio:      decimal.Zero,
			Active:           false,
		}}
		cancel.ActionsComplete = true
		receipt := store(t, conn, cancel)
		if receipt.Actions != 1 {
			t.Fatalf("explicit cancel receipt.Actions = %d, want 1", receipt.Actions)
		}
		if a, rev, _ := latestActionRow(t, conn, aapl, day(3)); a || rev != 2 {
			t.Fatalf("explicit cancel state: active=%v rev=%d", a, rev)
		}
		_, before := history(t, conn, aapl, ft(10))
		_, after := history(t, conn, aapl, ft(11))
		if len(before) != 1 || len(after) != 0 {
			t.Fatalf("cutoff read failed: before=%+v after=%+v", before, after)
		}

		backup := fbatch(ft(12), "r4")
		backup.IsBackup, backup.ActionsComplete = true, true
		backup.Source, backup.Actions = security.VendorTiingo, seed.Actions
		if r := store(t, conn, backup); r.Actions != 0 {
			t.Fatalf("backup reactivated a cancelled event: %+v", r)
		}
	})
}
