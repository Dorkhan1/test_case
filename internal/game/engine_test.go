package game

import (
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func newTestEngine(t *testing.T, seed int64) (*Engine, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "game.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e, err := NewEngine(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.NewGame(seed); err != nil {
		t.Fatal(err)
	}
	return e, path
}

func mustReconcile(t *testing.T, e *Engine) {
	t.Helper()
	checks, err := e.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		if !c.OK {
			t.Errorf("сверка не сошлась: %s: ожидалось %s, получено %s", c.Name, c.Expected, c.Actual)
		}
	}
}

// receiveNow — тестовый помощник: все заказы в пути приезжают прямо сейчас
// (без прокрутки времени, чтобы покупатели не меняли остатки).
func receiveNow(t *testing.T, e *Engine) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.do(func(tx *txn) error {
		now := tx.st.nowTick()
		for _, o := range tx.st.Orders {
			o.ArriveTick = now
		}
		return tx.receiveDue()
	}); err != nil {
		t.Fatal(err)
	}
}

func opsCount(t *testing.T, e *Engine) int64 {
	var n int64
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM operations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeliveryAndSale(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	p, _ := ProductByID("water")

	if _, err := e.Order(s.ID, "water", 20); err != nil {
		t.Fatal(err)
	}
	// заказ оформлен: товар в пути, касса не изменилась, но деньги зарезервированы
	fee := Stages[0].DeliveryFee
	if s.Stock["water"].Qty != 0 || e.st.InTransit(s.ID, "water") != 20 || s.Cash != StartCash || e.st.Reserved(s.ID) != 20*p.BuyPrice+fee {
		t.Fatalf("после заказа: остаток %d, в пути %d, касса %d, резерв %d", s.Stock["water"].Qty, e.st.InTransit(s.ID, "water"), s.Cash, e.st.Reserved(s.ID))
	}
	receiveNow(t, e)
	if got := s.Stock["water"].Qty; got != 20 {
		t.Fatalf("после поставки остаток %d, ожидали 20", got)
	}
	if got, want := s.Cash, int64(StartCash)-20*p.BuyPrice-fee; got != want {
		t.Fatalf("после поставки касса %d, ожидали %d", got, want)
	}

	cashBefore := s.Cash
	if _, err := e.Sell(s.ID, "water", 3); err != nil {
		t.Fatal(err)
	}
	if got := s.Stock["water"].Qty; got != 17 {
		t.Fatalf("после продажи остаток %d, ожидали 17", got)
	}
	if got, want := s.Cash, cashBefore+3*p.BasePrice; got != want {
		t.Fatalf("после продажи касса %d, ожидали %d", got, want)
	}
	mustReconcile(t, e)

	// себестоимость продажи = 3 × закупочная, результат = выручка − себестоимость
	pnl, err := e.Report(nil, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	// результат = выручка − себестоимость − доставка
	if pnl.Revenue != 3*p.BasePrice || pnl.COGS != 3*p.BuyPrice || pnl.DeliveryFees != fee || pnl.Result != 3*(p.BasePrice-p.BuyPrice)-fee {
		t.Fatalf("неверный отчёт: %+v", pnl)
	}
	if pnl.Purchases != 20*p.BuyPrice {
		t.Fatalf("закупки %d", pnl.Purchases)
	}
}

func TestCannotSellMissingStock(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	e.Order(s.ID, "chips", 2)
	receiveNow(t, e)
	before, cash := opsCount(t, e), s.Cash

	_, err := e.Sell(s.ID, "chips", 3)
	if !errors.Is(err, ErrInsufficientStock) {
		t.Fatalf("ожидали ErrInsufficientStock, получили %v", err)
	}
	if s.Stock["chips"].Qty != 2 || s.Cash != cash || opsCount(t, e) != before {
		t.Fatal("неудачная продажа изменила состояние")
	}
	mustReconcile(t, e)
}

func TestOrderWithoutMoneyChangesNothing(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	// 40 × сыр недоступен на этапе 1, возьмём шоколад: 40 × 40 ₽ = 1600 ₽ — хватит,
	// поэтому сначала опустошим кассу изъятием.
	if _, err := e.Withdraw(s.ID, StartCash-1000); err != nil {
		t.Fatal(err)
	}
	before, cash := opsCount(t, e), s.Cash
	_, err := e.Order(s.ID, "choco", 10)
	if !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("ожидали ErrInsufficientFunds, получили %v", err)
	}
	if s.Cash != cash || s.Stock["choco"].Qty != 0 || opsCount(t, e) != before {
		t.Fatal("заказ без денег изменил состояние")
	}
	mustReconcile(t, e)
}

func TestWithdrawalIsNotExpense(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	e.Order(s.ID, "water", 10)
	receiveNow(t, e)
	e.Sell(s.ID, "water", 10)
	pnlBefore, _ := e.Report(nil, 1, 1)

	if _, err := e.Withdraw(s.ID, 100000); err != nil {
		t.Fatal(err)
	}
	pnlAfter, _ := e.Report(nil, 1, 1)
	if pnlAfter.Result != pnlBefore.Result {
		t.Fatalf("изъятие изменило результат: %d → %d", pnlBefore.Result, pnlAfter.Result)
	}
	if pnlAfter.Withdrawals != 100000 || e.st.Game.OwnerCash != 100000 {
		t.Fatalf("изъятие не учтено отдельно: %+v owner=%d", pnlAfter, e.st.Game.OwnerCash)
	}
	if _, err := e.Withdraw(s.ID, s.Cash+1); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("нельзя забрать больше, чем в кассе: %v", err)
	}
	if _, err := e.Deposit(s.ID, 200000); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("нельзя вложить больше, чем в кошельке: %v", err)
	}
	mustReconcile(t, e)
}

func TestRuleFiresAndRecordsWhy(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	water := "water"
	r, err := e.CreateRule(RuleInput{ProductID: &water, TriggerMode: "fixed", Threshold: 5, OrderMode: "upto", Qty: 30, OnInsufficient: "skip"})
	if err != nil {
		t.Fatal(err)
	}
	// остаток 0 ≤ 5 — правило сразу оформило заказ; товар в пути
	if r.Fired != 1 || e.st.InTransit(s.ID, "water") != 30 || s.Stock["water"].Qty != 0 {
		t.Fatalf("правило не сработало: fired %d, в пути %d", r.Fired, e.st.InTransit(s.ID, "water"))
	}
	// пока машина едет, правило не заказывает повторно (позиция = полка + в пути)
	if err := e.UpdateRule(r.ID, RuleInput{ProductID: &water, TriggerMode: "fixed", Threshold: 5, OrderMode: "upto", Qty: 30, OnInsufficient: "skip"}); err != nil {
		t.Fatal(err)
	}
	if r.Fired != 1 || len(e.st.Orders) != 1 {
		t.Fatalf("правило заказало повторно: fired %d, заказов %d", r.Fired, len(e.st.Orders))
	}
	receiveNow(t, e)
	page, err := e.Operations(OpFilter{RuleID: &r.ID, Types: []string{OpDelivery}})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Source != SrcRule || page.Items[0].Lines[0].StockBefore != 0 || page.Items[0].Lines[0].StockAfter != 30 {
		t.Fatalf("автопоставка записана неверно: %+v", page.Items)
	}
	if page.Items[0].Meta == nil || !strings.Contains(string(page.Items[0].Meta), `"threshold":5`) {
		t.Fatalf("в поставке нет причины срабатывания: %s", page.Items[0].Meta)
	}
	// продаём до порога → правило заказывает снова
	e.Sell(s.ID, "water", 26)
	if r.Fired != 2 || e.st.InTransit(s.ID, "water") != 26 {
		t.Fatalf("после продажи правило не дозаказало: в пути %d", e.st.InTransit(s.ID, "water"))
	}
	receiveNow(t, e)
	if s.Stock["water"].Qty != 30 {
		t.Fatalf("остаток %d", s.Stock["water"].Qty)
	}
	mustReconcile(t, e)
}

func TestRuleWithoutMoney(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	// в кассе 800 ₽: 300 ₽ — резерв на аренду, 100 ₽ — доставка, на товар остаётся 400 ₽,
	// а 20 бутылок стоят 500 ₽
	e.Withdraw(s.ID, StartCash-80000)
	water := "water"
	cash := s.Cash
	r, err := e.CreateRule(RuleInput{ProductID: &water, TriggerMode: "fixed", Threshold: 5, OrderMode: "fixed", Qty: 20, OnInsufficient: "skip"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Cash != cash || len(e.st.Orders) != 0 || r.Failed != 1 {
		t.Fatalf("skip: касса %d (была %d), заказов %d, failed %d", s.Cash, cash, len(e.st.Orders), r.Failed)
	}
	page, _ := e.Operations(OpFilter{Types: []string{OpOrderReject}})
	if len(page.Items) != 1 || page.Items[0].CashDelta != 0 {
		t.Fatalf("отказ не записан: %+v", page.Items)
	}

	// partial: свободных 400 ₽ хватает на 16 шт по 25 ₽, резерв не тронут
	e.UpdateRule(r.ID, RuleInput{ProductID: &water, TriggerMode: "fixed", Threshold: 5, OrderMode: "fixed", Qty: 20, OnInsufficient: "partial"})
	if e.st.InTransit(s.ID, "water") != 16 {
		t.Fatalf("partial: в пути %d", e.st.InTransit(s.ID, "water"))
	}
	receiveNow(t, e)
	if s.Stock["water"].Qty != 16 || s.Cash != 80000-16*2500-10000 {
		t.Fatalf("partial: остаток %d, касса %d", s.Stock["water"].Qty, s.Cash)
	}
	mustReconcile(t, e)
}

func TestTinyPartialOrderIsSkipped(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	// свободно 30 ₽: хватило бы на 1 бутылку, но машину за 100 ₽ ради 25 ₽ товара не гоняют
	e.Withdraw(1, StartCash-43000)
	water := "water"
	r, _ := e.CreateRule(RuleInput{ProductID: &water, TriggerMode: "fixed", Threshold: 5, OrderMode: "fixed", Qty: 20, OnInsufficient: "partial"})
	if len(e.st.Orders) != 0 || r.Failed != 1 {
		t.Fatalf("крошечный частичный заказ не пропущен: заказов %d, отказов %d", len(e.st.Orders), r.Failed)
	}
}

func TestGenerateReconcilesAndIsDeterministic(t *testing.T) {
	run := func() (int64, int64) {
		e, _ := newTestEngine(t, 42)
		for _, p := range []string{"water", "soda", "chips", "choco", "gum"} {
			pid := p
			if _, err := e.CreateRule(RuleInput{ProductID: &pid, TriggerMode: "fixed", Threshold: 8, OrderMode: "upto", Qty: 40, OnInsufficient: "partial"}); err != nil {
				if len(e.st.Rules) >= StageByLevel(1).MaxRules {
					break
				}
				t.Fatal(err)
			}
		}
		res, err := e.Generate(20)
		if err != nil {
			t.Fatal(err)
		}
		if res.Operations < 1000 {
			t.Fatalf("слишком мало операций: %d", res.Operations)
		}
		mustReconcile(t, e)
		return opsCount(t, e), e.st.Stores[0].Cash
	}
	n1, c1 := run()
	n2, c2 := run()
	if n1 != n2 || c1 != c2 {
		t.Fatalf("генерация с одним seed недетерминирована: %d/%d vs %d/%d", n1, c1, n2, c2)
	}
}

func TestAdaptationLearnsAndResets(t *testing.T) {
	e, _ := newTestEngine(t, 7)
	s := e.st.Stores[0]
	water := "water"
	// правило держит полку полной, чтобы почти весь спрос был виден как продажи
	e.CreateRule(RuleInput{TriggerMode: "fixed", Threshold: 15, OrderMode: "upto", Qty: 40, OnInsufficient: "partial"})
	_ = water

	k := AdaptKey{s.ID, "water"}
	initial := e.st.Adapt[k].Forecast
	if _, err := e.Generate(25); err != nil {
		t.Fatal(err)
	}
	learned := e.st.Adapt[k].Forecast

	// «истинный» средний дневной спрос на воду у ларька
	loc, _ := LocationByID("stop")
	var totalW float64
	for i := range Catalog {
		if Catalog[i].Stage == 1 {
			totalW += TrueDemandWeight(&Catalog[i], loc, 10)
		}
	}
	p, _ := ProductByID("water")
	trueDaily := Stages[0].Traffic * TrueDemandWeight(p, loc, 10) / totalW * 1.5 * 1.2 // ~корзина 1.5 × кол-во 1.2
	if math.Abs(learned-trueDaily) > math.Abs(initial-trueDaily) {
		t.Fatalf("прогноз не приблизился к реальному спросу: план %.1f, выучено %.1f, реально ≈ %.1f", initial, learned, trueDaily)
	}

	ops, cash := opsCount(t, e), s.Cash
	if err := e.ResetAdaptation(false); err != nil {
		t.Fatal(err)
	}
	if e.st.Adapt[k].Forecast != initial || e.st.Adapt[k].Samples != 0 {
		t.Fatalf("сброс не вернул план: %.2f", e.st.Adapt[k].Forecast)
	}
	if opsCount(t, e) != ops || s.Cash != cash {
		t.Fatal("сброс адаптации изменил проведённые операции")
	}
	mustReconcile(t, e)
}

func TestPersistenceAfterRestart(t *testing.T) {
	e, path := newTestEngine(t, 3)
	e.Order(1, "gum", 15)
	receiveNow(t, e)
	if _, err := e.Sell(1, "gum", 4); err != nil {
		t.Fatal(err)
	}
	e.Withdraw(1, 50000)
	e.Generate(2)
	if _, err := e.Order(1, "water", 10); err != nil { // заказ в пути на момент выключения
		t.Fatal(err)
	}
	// после команд состояние могло быть перечитано — берём актуальные объекты
	s := e.st.Stores[0]
	wantCash, wantQty, wantOwner, wantDay := s.Cash, s.Stock["gum"].Qty, e.st.Game.OwnerCash, e.st.Game.Day
	wantFc := e.st.Adapt[AdaptKey{s.ID, "gum"}].Forecast
	wantOrder := *e.st.Orders[0]
	e.db.Close()

	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e2, err := NewEngine(db)
	if err != nil {
		t.Fatal(err)
	}
	s2 := e2.st.Stores[0]
	if s2.Cash != wantCash || s2.Stock["gum"].Qty != wantQty || e2.st.Game.OwnerCash != wantOwner || e2.st.Game.Day != wantDay ||
		e2.st.Adapt[AdaptKey{s2.ID, "gum"}].Forecast != wantFc {
		t.Fatal("состояние не восстановилось после перезапуска")
	}
	if len(e2.st.Orders) != 1 || e2.st.Orders[0].Qty != wantOrder.Qty || e2.st.Orders[0].ArriveTick != wantOrder.ArriveTick ||
		e2.st.Reserved(1) != wantOrder.Total() {
		t.Fatalf("заказ в пути потерялся: %+v", e2.st.Orders)
	}
	mustReconcile(t, e2)
}

func TestProgressionToChain(t *testing.T) {
	e, _ := newTestEngine(t, 11)
	s := e.st.Stores[0]
	e.CreateRule(RuleInput{TriggerMode: "fixed", Threshold: 10, OrderMode: "upto", Qty: 40, OnInsufficient: "partial"})
	if err := e.Upgrade("", ""); err == nil {
		t.Fatal("переход без выполненных условий должен быть запрещён")
	}
	for i := 0; i < 40 && e.st.Game.Stage == 1; i++ {
		e.Generate(1)
		if err := e.Upgrade("", ""); err == nil {
			break
		}
	}
	if e.st.Game.Stage != 2 {
		t.Fatalf("не дошли до магазина, касса %s", FormatRub(s.Cash))
	}
	if s.Stock["coffee"] == nil {
		t.Fatal("после перехода не появились новые товары")
	}
	mustReconcile(t, e)

	for i := 0; i < 60 && e.st.Game.Stage == 2; i++ {
		e.Generate(1)
		if err := e.Upgrade("", "office"); err == nil {
			break
		}
	}
	if e.st.Game.Stage != 3 || len(e.st.Stores) != 2 {
		t.Fatalf("не дошли до сети: этап %d, точек %d, касса %s", e.st.Game.Stage, len(e.st.Stores), FormatRub(s.Cash))
	}
	t.Logf("сеть открыта на дне %d", e.st.Game.Day)
	e.Generate(5)
	mustReconcile(t, e)
}

func TestBranchesDoNotFallIntoCashSpiral(t *testing.T) {
	e, _ := newTestEngine(t, 42)
	e.CreateRule(RuleInput{TriggerMode: "forecast", OrderMode: "forecast", OnInsufficient: "partial"})
	for i := 0; i < 80 && len(e.st.Stores) < 3; i++ {
		e.Generate(1)
		if e.st.Game.Stage < 3 {
			e.Upgrade("", "office")
		} else {
			e.OpenBranch(1, "", "suburb")
		}
	}
	if len(e.st.Stores) < 3 {
		t.Fatalf("сеть не построилась: точек %d", len(e.st.Stores))
	}
	e.Generate(20)
	for _, s := range e.st.Stores {
		if s.Cash < 0 {
			t.Errorf("«%s» в кассовом разрыве: %s", s.Name, FormatRub(s.Cash))
		}
	}
	mustReconcile(t, e)
}

// Заказ приезжает через LeadHours рабочих часов, а не мгновенно.
func TestOrderArrivesAfterLeadTime(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	lead := Stages[0].LeadHours
	if _, err := e.Order(s.ID, "water", 20); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Advance(lead-1, false); err != nil {
		t.Fatal(err)
	}
	if q := e.st.Stores[0].Stock["water"].Qty; q != 0 || e.st.InTransit(s.ID, "water") != 20 {
		t.Fatalf("за час до приезда: остаток %d, в пути %d", q, e.st.InTransit(s.ID, "water"))
	}
	if _, err := e.Advance(1, false); err != nil {
		t.Fatal(err)
	}
	if q := e.st.Stores[0].Stock["water"].Qty; q != 20 || len(e.st.Orders) != 0 {
		t.Fatalf("в срок приезда: остаток %d, заказов в пути %d", q, len(e.st.Orders))
	}
	mustReconcile(t, e)
}

// Заказ, сделанный перед закрытием, приезжает утром: ночь не считается.
func TestOrderArrivesOvernight(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	if _, err := e.Advance(CloseHour-OpenHour-1, false); err != nil { // день 1, 21:00
		t.Fatal(err)
	}
	if _, err := e.Order(s.ID, "water", 20); err != nil {
		t.Fatal(err)
	}
	o := e.st.Orders[0]
	if o.ArriveDay != 2 || o.ArriveHour != OpenHour+Stages[0].LeadHours-1 {
		t.Fatalf("ожидали приезд в день 2 в %d:00, получили день %d %d:00", OpenHour+Stages[0].LeadHours-1, o.ArriveDay, o.ArriveHour)
	}
	if _, err := e.Advance(Stages[0].LeadHours-1, false); err != nil { // закрытие и утро дня 2
		t.Fatal(err)
	}
	if e.st.InTransit(s.ID, "water") != 20 {
		t.Fatal("заказ приехал раньше срока")
	}
	if _, err := e.Advance(1, false); err != nil {
		t.Fatal(err)
	}
	if q := e.st.Stores[0].Stock["water"].Qty; q != 20 {
		t.Fatalf("утром остаток %d, ожидали 20", q)
	}
	mustReconcile(t, e)
}

// Если к приезду денег нет (владелец забрал), поставщик уезжает: остатки и касса не меняются.
func TestDeliveryRejectedWhenCashGone(t *testing.T) {
	e, _ := newTestEngine(t, 1)
	s := e.st.Stores[0]
	if _, err := e.Order(s.ID, "water", 20); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Withdraw(s.ID, StartCash-1000); err != nil {
		t.Fatal(err)
	}
	receiveNow(t, e)
	s = e.st.Stores[0]
	if s.Stock["water"].Qty != 0 || s.Cash != 1000 || len(e.st.Orders) != 0 {
		t.Fatalf("после отказа: остаток %d, касса %d, в пути %d", s.Stock["water"].Qty, s.Cash, len(e.st.Orders))
	}
	var status string
	var rejects int
	e.db.QueryRow(`SELECT status FROM orders`).Scan(&status)
	e.db.QueryRow(`SELECT COUNT(*) FROM operations WHERE type = ?`, OpOrderReject).Scan(&rejects)
	if status != "rejected" || rejects != 1 {
		t.Fatalf("статус заказа %q, операций отказа %d", status, rejects)
	}
	mustReconcile(t, e)
}

// Прогноз должен влиять на результат: правило по прогнозу против наивного «≤1 → 3 шт»
// на одном и том же потоке покупателей. До введения времени доставки обе политики
// давали одинаковую выручку и ноль упущенных продаж — адаптация ни на что не влияла.
func TestForecastRuleBeatsNaiveRule(t *testing.T) {
	run := func(in RuleInput) (lost int64, result int64) {
		e, _ := newTestEngine(t, 42)
		if _, err := e.CreateRule(in); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Generate(14); err != nil {
			t.Fatal(err)
		}
		e.db.QueryRow(`SELECT COALESCE(SUM(l.qty),0) FROM operations o JOIN op_lines l ON l.op_id = o.id
			WHERE o.type = 'lost_sale' AND l.reason = 'нет в наличии'`).Scan(&lost)
		pnl, err := e.Report(nil, 1, e.st.Game.Day-1)
		if err != nil {
			t.Fatal(err)
		}
		mustReconcile(t, e)
		return lost, pnl.Result
	}
	naiveLost, naiveRes := run(RuleInput{TriggerMode: "fixed", Threshold: 1, OrderMode: "fixed", Qty: 3, OnInsufficient: "partial"})
	fcLost, fcRes := run(RuleInput{TriggerMode: "forecast", OrderMode: "forecast", OnInsufficient: "partial"})
	t.Logf("наивное: упущено %d, результат %s; по прогнозу: упущено %d, результат %s", naiveLost, FormatRub(naiveRes), fcLost, FormatRub(fcRes))
	if fcLost*5 > naiveLost {
		t.Errorf("правило по прогнозу должно упускать намного меньше: %d против %d", fcLost, naiveLost)
	}
	if fcRes <= naiveRes {
		t.Errorf("правило по прогнозу должно давать больший результат: %d против %d", fcRes, naiveRes)
	}
}

// При переезде план пересчитывается под новый этап, а выученный прогноз
// масштабируется на рост трафика. Раньше сброс возвращал к плану ларька,
// а прогноз неделю догонял втрое выросший поток.
func TestStageUpRescalesForecasts(t *testing.T) {
	e, _ := newTestEngine(t, 42)
	if _, err := e.CreateRule(RuleInput{TriggerMode: "forecast", OrderMode: "forecast", OnInsufficient: "partial"}); err != nil {
		t.Fatal(err)
	}
	// запоминаем прогноз воды накануне переезда
	var before float64
	for i := 0; i < 40 && e.st.Game.Stage == 1; i++ {
		e.Generate(1)
		before = e.st.Adapt[AdaptKey{1, "water"}].Forecast
		e.Upgrade("", "")
	}
	if e.st.Game.Stage != 2 {
		t.Fatal("не дошли до магазина")
	}
	water, _ := ProductByID("water")
	loc, _ := LocationByID(e.st.Stores[0].Location)
	ratio := Stages[1].Traffic / Stages[0].Traffic
	a := e.st.Adapt[AdaptKey{1, "water"}]
	if want := planForecast(water, 2, loc); a.Initial != want {
		t.Fatalf("план воды после переезда %.1f, ожидали план магазина %.1f", a.Initial, want)
	}
	if want := round2(before * ratio); math.Abs(a.Forecast-want) > 0.01 {
		t.Fatalf("прогноз воды %.2f, ожидали %.2f × %.2f = %.2f", a.Forecast, before, ratio, want)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM adaptation_log WHERE kind = 'rescale'`).Scan(&n)
	if n == 0 {
		t.Fatal("пересчёт не записан в историю адаптации")
	}
	// сброс возвращает к плану магазина, а не ларька
	if err := e.ResetAdaptation(false); err != nil {
		t.Fatal(err)
	}
	if a := e.st.Adapt[AdaptKey{1, "water"}]; a.Forecast != planForecast(water, 2, loc) {
		t.Fatalf("после сброса прогноз %.1f, ожидали план магазина %.1f", a.Forecast, planForecast(water, 2, loc))
	}
	mustReconcile(t, e)
}

// Смена цены: прогноз для заказа (ожидаемые продажи) сразу реагирует на новую цену
// и уточняется по отказам «дорого» в течение дня, а выученный желаемый спрос
// остаётся на месте. Раньше прогноз учил только продажи: после подорожания он
// несколько дней сползал вниз, а правило всё это время заказывало по старым объёмам.
func TestPriceChangeAdjustsOrderForecastNotDemand(t *testing.T) {
	e, _ := newTestEngine(t, 42)
	if _, err := e.CreateRule(RuleInput{TriggerMode: "forecast", OrderMode: "forecast", OnInsufficient: "partial"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Generate(7); err != nil {
		t.Fatal(err)
	}
	k := AdaptKey{1, "chips"}
	demandBefore := e.st.Adapt[k].Forecast
	orderBefore := e.st.orderForecast(1, "chips")
	if math.Abs(orderBefore-demandBefore) > 0.01 {
		t.Fatalf("при базовой цене прогноз для заказа %.2f должен совпадать со спросом %.2f", orderBefore, demandBefore)
	}

	chips, _ := ProductByID("chips")
	if _, err := e.SetPrice(1, "chips", chips.BasePrice*2); err != nil {
		t.Fatal(err)
	}
	// сразу после смены цены — априорная оценка, без ожидания конца дня
	if got := e.st.orderForecast(1, "chips"); got > orderBefore*0.5 {
		t.Fatalf("сразу после подорожания вдвое прогноз для заказа %.2f (был %.2f)", got, orderBefore)
	}

	// за 3 дня при высокой цене: конверсия выучена по отказам «дорого»
	if _, err := e.Generate(3); err != nil {
		t.Fatal(err)
	}
	a := e.st.Adapt[k]
	var accepted, lostPrice float64 // согласились на цену = купили + хотели, но не было на полке
	e.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN l.reason<>'дорого' THEN l.qty END),0), COALESCE(SUM(CASE WHEN l.reason='дорого' THEN l.qty END),0)
		FROM operations o JOIN op_lines l ON l.op_id=o.id WHERE o.type IN ('sale','lost_sale') AND l.product_id='chips' AND o.store_id=1 AND o.day >= 8`).Scan(&accepted, &lostPrice)
	trueConv := accepted / (accepted + lostPrice)
	conv := a.conversion(chips, chips.BasePrice*2)
	t.Logf("спрос %.1f → %.1f; конверсия выучена %.2f (априорно %.2f, по журналу ≈%.2f, n=%d)",
		demandBefore, a.Forecast, conv, priorConversion(chips, chips.BasePrice*2), trueConv, a.ConvWanted)
	if a.ConvPrice != chips.BasePrice*2 || a.ConvWanted < 20 {
		t.Fatalf("конверсия не копится при новой цене: цена %d, n=%d", a.ConvPrice, a.ConvWanted)
	}
	// выучено по данным, а не взято из априорной оценки
	if math.Abs(conv-trueConv) > 0.03 || math.Abs(conv-priorConversion(chips, chips.BasePrice*2)) < 0.05 {
		t.Errorf("выученная конверсия %.2f далека от наблюдаемой %.2f", conv, trueConv)
	}
	// желаемый спрос не упал вслед за продажами
	if a.Forecast < demandBefore*0.75 {
		t.Errorf("желаемый спрос упал после подорожания: %.1f → %.1f", demandBefore, a.Forecast)
	}
	mustReconcile(t, e)
}
