package api_test

// Тесты HTTP-слоя: настоящий обработчик (httptest) + настоящий движок на временной SQLite.
// Проверяют контракт API: коды ответов, формат ошибок, что ответ на действие
// содержит новое состояние и что неудачные действия ничего не меняют.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shopgame/internal/api"
	"shopgame/internal/game"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard) // middleware логирует каждый POST — в тестах это шум
	os.Exit(m.Run())
}

type client struct {
	t *testing.T
	h http.Handler
}

func newClient(t *testing.T) *client {
	t.Helper()
	db, err := game.OpenDB(filepath.Join(t.TempDir(), "game.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	eng, err := game.NewEngine(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.NewGame(42); err != nil {
		t.Fatal(err)
	}
	return &client{t: t, h: api.New(eng, nil)}
}

// call выполняет запрос и возвращает код ответа и тело.
func (c *client) call(method, path string, body any) (int, []byte) {
	c.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b) // «сырое» тело — для проверки кривого JSON
	default:
		buf, _ := json.Marshal(b)
		r = bytes.NewReader(buf)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// ok — запрос должен вернуть 200; тело декодируется в out.
func (c *client) ok(method, path string, body, out any) {
	c.t.Helper()
	code, raw := c.call(method, path, body)
	if code != http.StatusOK {
		c.t.Fatalf("%s %s: код %d, ожидали 200: %s", method, path, code, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			c.t.Fatalf("%s %s: не JSON: %v: %s", method, path, err, raw)
		}
	}
}

type apiErr struct {
	Error string `json:"error"`
	Kind  string `json:"kind"`
}

// fail — запрос должен вернуть указанный код и ошибку в формате {"error", "kind"}.
func (c *client) fail(method, path string, body any, wantCode int) apiErr {
	c.t.Helper()
	code, raw := c.call(method, path, body)
	if code != wantCode {
		c.t.Fatalf("%s %s: код %d, ожидали %d: %s", method, path, code, wantCode, raw)
	}
	var e apiErr
	if err := json.Unmarshal(raw, &e); err != nil || e.Error == "" {
		c.t.Fatalf("%s %s: ошибка не в формате {error, kind}: %s", method, path, raw)
	}
	return e
}

func (c *client) state() game.StateView {
	c.t.Helper()
	var s game.StateView
	c.ok("GET", "/api/state", nil, &s)
	return s
}

type withState struct {
	OpID  int64          `json:"op_id"`
	State game.StateView `json:"state"`
}

func item(s game.StateView, storeIdx int, pid string) game.ItemView {
	for _, it := range s.Stores[storeIdx].Items {
		if it.ProductID == pid {
			return it
		}
	}
	panic("нет товара " + pid)
}

func (c *client) reconcileOK() {
	c.t.Helper()
	var checks []game.Check
	c.ok("GET", "/api/reconcile", nil, &checks)
	if len(checks) == 0 {
		c.t.Fatal("сверка вернула пустой список")
	}
	for _, ch := range checks {
		if !ch.OK {
			c.t.Errorf("сверка: %s: по журналу %s, фактически %s", ch.Name, ch.Expected, ch.Actual)
		}
	}
}

// ---------- тесты ----------

func TestStateOfNewGame(t *testing.T) {
	c := newClient(t)
	s := c.state()
	if s.Game.Day != 1 || s.Game.Stage != 1 || len(s.Stores) != 1 {
		t.Fatalf("неожиданный старт: день %d, этап %d, точек %d", s.Game.Day, s.Game.Stage, len(s.Stores))
	}
	if s.Stores[0].Cash != game.StartCash || s.Game.OwnerCash != 0 {
		t.Fatalf("касса %d, кошелёк %d", s.Stores[0].Cash, s.Game.OwnerCash)
	}
	if len(s.Stores[0].Items) != 5 || len(s.Requirements) == 0 || s.NextStage == nil {
		t.Fatal("в состоянии нет товаров ларька или условий перехода")
	}
}

func TestOrderAndSellReturnNewState(t *testing.T) {
	c := newClient(t)
	var res withState
	fee := game.Stages[0].DeliveryFee
	c.ok("POST", "/api/stores/1/order", map[string]any{"product_id": "water", "qty": 30}, &res)
	// заказ в пути: на полке пусто, касса та же, но сумма с доставкой зарезервирована
	if res.OpID == 0 || item(res.State, 0, "water").Qty != 0 || item(res.State, 0, "water").InTransit != 30 ||
		res.State.Stores[0].Cash != game.StartCash || res.State.Stores[0].Reserved != 30*2500+fee || len(res.State.Orders) != 1 {
		t.Fatalf("заказ: op %d, остаток %d, в пути %d, касса %d, резерв %d", res.OpID, item(res.State, 0, "water").Qty,
			item(res.State, 0, "water").InTransit, res.State.Stores[0].Cash, res.State.Stores[0].Reserved)
	}

	// через LeadHours рабочих часов машина приезжает (до этого полки пусты — продаж нет)
	c.ok("POST", "/api/sim/advance", map[string]any{"hours": game.Stages[0].LeadHours}, &res)
	if item(res.State, 0, "water").Qty != 30 || res.State.Stores[0].Cash != game.StartCash-30*2500-fee || res.State.Stores[0].Reserved != 0 {
		t.Fatalf("приёмка: остаток %d, касса %d, резерв %d", item(res.State, 0, "water").Qty, res.State.Stores[0].Cash, res.State.Stores[0].Reserved)
	}

	c.ok("POST", "/api/stores/1/sell", map[string]any{"product_id": "water", "qty": 4}, &res)
	if item(res.State, 0, "water").Qty != 26 || res.State.Stores[0].Cash != game.StartCash-30*2500-fee+4*5000 {
		t.Fatalf("продажа: остаток %d, касса %d", item(res.State, 0, "water").Qty, res.State.Stores[0].Cash)
	}
	if res.State.RevenueToday != 4*5000 {
		t.Fatalf("выручка %d", res.State.RevenueToday)
	}

	// операцию можно найти по номеру, и в ней видно остаток до/после
	var page game.OpPage
	c.ok("GET", fmt.Sprintf("/api/operations?q=%%23%d", res.OpID), nil, &page)
	if len(page.Items) != 1 || page.Items[0].Type != "sale" {
		t.Fatalf("поиск по #id: %+v", page.Items)
	}
	l := page.Items[0].Lines[0]
	if l.StockBefore != 30 || l.StockAfter != 26 || l.QtyDelta != -4 {
		t.Fatalf("строка продажи: %+v", l)
	}
	c.reconcileOK()
}

func TestSellMissingStockIs422AndChangesNothing(t *testing.T) {
	c := newClient(t)
	before := c.state()
	e := c.fail("POST", "/api/stores/1/sell", map[string]any{"product_id": "gum", "qty": 5}, http.StatusUnprocessableEntity)
	if e.Kind != "insufficient_stock" || !strings.Contains(e.Error, "на полке только 0") {
		t.Fatalf("ошибка: %+v", e)
	}
	after := c.state()
	if after.OpsCount != before.OpsCount || after.Stores[0].Cash != before.Stores[0].Cash {
		t.Fatal("неудачная продажа изменила состояние")
	}
}

func TestOrderWithoutMoneyIs422AndExplains(t *testing.T) {
	c := newClient(t)
	c.ok("POST", "/api/stores/1/withdraw", map[string]any{"amount": game.StartCash - 10000}, nil) // в кассе 100 ₽
	before := c.state()

	e := c.fail("POST", "/api/stores/1/order", map[string]any{"product_id": "chips", "qty": 10}, http.StatusUnprocessableEntity)
	if e.Kind != "insufficient_funds" {
		t.Fatalf("kind = %q", e.Kind)
	}
	// игроку объясняют: сколько стоит, сколько есть, сколько не хватает и что ничего не изменилось
	for _, want := range []string{"450 ₽", "доставка 100 ₽", "550 ₽", "в кассе 100 ₽", "не хватает 450 ₽", "не изменились"} {
		if !strings.Contains(e.Error, want) {
			t.Errorf("в сообщении нет %q: %s", want, e.Error)
		}
	}
	after := c.state()
	if after.OpsCount != before.OpsCount || after.Stores[0].Cash != 10000 || item(after, 0, "chips").Qty != 0 {
		t.Fatal("заказ без денег изменил состояние")
	}
}

func TestBadRequests(t *testing.T) {
	c := newClient(t)
	cases := []struct {
		name, method, path string
		body               any
		code               int
	}{
		{"кривой JSON", "POST", "/api/stores/1/order", `{"product_id": `, http.StatusBadRequest},
		{"нечисловой id магазина", "POST", "/api/stores/abc/order", map[string]any{"product_id": "water", "qty": 1}, http.StatusBadRequest},
		{"нулевое количество", "POST", "/api/stores/1/order", map[string]any{"product_id": "water", "qty": 0}, http.StatusBadRequest},
		{"больше вместимости полки", "POST", "/api/stores/1/order", map[string]any{"product_id": "water", "qty": 41}, http.StatusBadRequest},
		{"несуществующий магазин", "POST", "/api/stores/99/order", map[string]any{"product_id": "water", "qty": 1}, http.StatusNotFound},
		{"товар следующего этапа", "POST", "/api/stores/1/order", map[string]any{"product_id": "coffee", "qty": 1}, http.StatusNotFound},
		{"цена вне диапазона", "POST", "/api/stores/1/price", map[string]any{"product_id": "water", "price": 1}, http.StatusBadRequest},
		{"отрицательное изъятие", "POST", "/api/stores/1/withdraw", map[string]any{"amount": -100}, http.StatusBadRequest},
		{"advance на 0 часов", "POST", "/api/sim/advance", map[string]any{"hours": 0}, http.StatusBadRequest},
		{"генерация на 1000 дней", "POST", "/api/sim/generate", map[string]any{"days": 1000}, http.StatusBadRequest},
		{"история адаптации без магазина", "GET", "/api/adaptation/history?product=water", nil, http.StatusBadRequest},
		{"переход без выполненных условий", "POST", "/api/upgrade", map[string]any{}, http.StatusBadRequest},
		{"филиал на этапе ларька", "POST", "/api/branches", map[string]any{"from_store": 1, "location": "office"}, http.StatusBadRequest},
		{"перевод на этапе ларька", "POST", "/api/transfer", map[string]any{"from": 1, "to": 2, "amount": 100}, http.StatusBadRequest},
	}
	before := c.state()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c.t = t
			c.fail(tc.method, tc.path, tc.body, tc.code)
		})
	}
	c.t = t
	if after := c.state(); after.OpsCount != before.OpsCount || after.Stores[0].Cash != before.Stores[0].Cash {
		t.Fatal("ошибочные запросы изменили состояние")
	}
}

func TestWrongMethodIs405(t *testing.T) {
	c := newClient(t)
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/rules"},
		{"DELETE", "/api/state"},
		{"GET", "/api/stores/1/order"},
	} {
		if code, _ := c.call(r.method, r.path, nil); code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: код %d, ожидали 405", r.method, r.path, code)
		}
	}
}

func TestWithdrawAndDepositKeepOwnerMoneySeparate(t *testing.T) {
	c := newClient(t)
	c.ok("POST", "/api/stores/1/order", map[string]any{"product_id": "water", "qty": 10}, nil)
	c.ok("POST", "/api/sim/advance", map[string]any{"hours": game.Stages[0].LeadHours}, nil)
	c.ok("POST", "/api/stores/1/sell", map[string]any{"product_id": "water", "qty": 10}, nil)
	var before game.PnL
	c.ok("GET", "/api/report?from=1&to=1", nil, &before)

	var res withState
	c.ok("POST", "/api/stores/1/withdraw", map[string]any{"amount": 200000}, &res)
	if res.State.Game.OwnerCash != 200000 {
		t.Fatalf("кошелёк %d", res.State.Game.OwnerCash)
	}
	c.ok("POST", "/api/stores/1/deposit", map[string]any{"amount": 50000}, &res)
	if res.State.Game.OwnerCash != 150000 {
		t.Fatalf("кошелёк после вложения %d", res.State.Game.OwnerCash)
	}
	e := c.fail("POST", "/api/stores/1/deposit", map[string]any{"amount": 150001}, http.StatusUnprocessableEntity)
	if e.Kind != "insufficient_funds" {
		t.Fatalf("kind = %q", e.Kind)
	}

	var after game.PnL
	c.ok("GET", "/api/report?from=1&to=1", nil, &after)
	if after.Result != before.Result {
		t.Fatalf("деньги владельца изменили результат: %d → %d", before.Result, after.Result)
	}
	if after.Withdrawals != 200000 || after.Deposits != 50000 {
		t.Fatalf("изъятия %d, вложения %d", after.Withdrawals, after.Deposits)
	}
	if after.CashEnd != res.State.Stores[0].Cash {
		t.Fatalf("касса по отчёту %d, по состоянию %d", after.CashEnd, res.State.Stores[0].Cash)
	}
	c.reconcileOK()
}

func TestRulesCRUD(t *testing.T) {
	c := newClient(t)
	water := "water"
	rule := map[string]any{"product_id": water, "trigger_mode": "fixed", "threshold": 5, "order_mode": "upto", "qty": 30, "on_insufficient": "skip"}

	// предпросмотр ничего не меняет и показывает, что правило сработает
	var prev []game.RulePreview
	c.ok("POST", "/api/rules/preview", rule, &prev)
	if len(prev) != 1 || !prev[0].Fire || prev[0].Qty != 30 {
		t.Fatalf("предпросмотр: %+v", prev)
	}
	if s := c.state(); s.OpsCount != 0 || len(s.Rules) != 0 {
		t.Fatal("предпросмотр изменил состояние")
	}

	// создание: правило сразу сработало (остаток 0 ≤ 5) — 30 шт. в пути
	var res withState
	c.ok("POST", "/api/rules", rule, &res)
	if len(res.State.Rules) != 1 || res.State.Rules[0].Fired != 1 || item(res.State, 0, "water").InTransit != 30 {
		t.Fatalf("после создания: %+v, в пути %d", res.State.Rules, item(res.State, 0, "water").InTransit)
	}
	// пока заказ в пути, правило не заказывает повторно
	c.ok("POST", "/api/sim/advance", map[string]any{"hours": 1}, &res)
	if res.State.Rules[0].Fired != 1 {
		t.Fatalf("правило заказало повторно, пока товар в пути: %d", res.State.Rules[0].Fired)
	}
	id := res.State.Rules[0].ID
	if res.State.Rules[0].Description == "" {
		t.Error("у правила нет описания для игрока")
	}

	// автопоставка видна в журнале с фильтром по правилу
	var page game.OpPage
	c.ok("GET", fmt.Sprintf("/api/operations?rule=%d&source=rule", id), nil, &page)
	if page.Totals.Count != 1 || page.Items[0].RuleID == nil || *page.Items[0].RuleID != id {
		t.Fatalf("операции правила: %+v", page.Totals)
	}

	// выключение
	rule["enabled"] = false
	c.ok("PUT", fmt.Sprintf("/api/rules/%d", id), rule, &res)
	if res.State.Rules[0].Enabled {
		t.Fatal("правило не выключилось")
	}

	// некорректное правило и лимит этапа (на ларьке — 2 правила)
	c.fail("POST", "/api/rules", map[string]any{"trigger_mode": "never", "order_mode": "fixed", "qty": 1, "on_insufficient": "skip"}, http.StatusBadRequest)
	c.ok("POST", "/api/rules", rule, nil)
	e := c.fail("POST", "/api/rules", rule, http.StatusBadRequest)
	if !strings.Contains(e.Error, "не больше 2") {
		t.Fatalf("лимит правил: %s", e.Error)
	}

	// удаление: операции правила остаются в журнале
	c.ok("DELETE", fmt.Sprintf("/api/rules/%d", id), nil, &res)
	c.fail("DELETE", fmt.Sprintf("/api/rules/%d", id), nil, http.StatusNotFound)
	c.ok("GET", fmt.Sprintf("/api/operations?rule=%d", id), nil, &page)
	if page.Totals.Count != 1 {
		t.Fatal("после удаления правила пропали его операции")
	}
}

func TestAdvanceReturnsVisitsForAnimation(t *testing.T) {
	c := newClient(t)
	for _, p := range []string{"water", "soda", "chips", "choco", "gum"} {
		c.ok("POST", "/api/stores/1/order", map[string]any{"product_id": p, "qty": 20}, nil)
	}
	var res struct {
		Result game.AdvanceResult `json:"result"`
		State  game.StateView     `json:"state"`
	}
	// 12:00–13:00 — час с хорошим трафиком; проматываем до него без визитов
	c.ok("POST", "/api/sim/advance", map[string]any{"hours": 4}, nil)
	c.ok("POST", "/api/sim/advance", map[string]any{"hours": 1, "visits": true}, &res)
	if res.State.Game.Hour != 13 {
		t.Fatalf("час %d, ожидали 13", res.State.Game.Hour)
	}
	if len(res.Result.Visits) == 0 || res.Result.Operations == 0 {
		t.Fatalf("за час нет покупателей: %+v", res.Result)
	}
	var revenue int64
	for _, v := range res.Result.Visits {
		revenue += v.Amount
	}
	if revenue == 0 {
		t.Fatal("ни один покупатель ничего не купил")
	}
	// до закрытия дня — аренда списана, день сменился
	c.ok("POST", "/api/sim/advance", map[string]any{"hours": game.CloseHour - 13}, &res)
	if res.State.Game.Day != 2 || res.State.Game.Hour != game.OpenHour || res.Result.DaysClosed != 1 {
		t.Fatalf("день не закрылся: %+v", res.State.Game)
	}
	// расходы: 5 доставок по заказам + аренда за день
	var exp game.OpPage
	c.ok("GET", "/api/operations?type=expense", nil, &exp)
	if exp.Totals.Count != 6 || exp.Totals.ByType["expense"] != game.Stages[0].Rent+5*game.Stages[0].DeliveryFee {
		t.Fatalf("расходы: %+v", exp.Totals)
	}
}

func TestGenerateBigFlowThenFilterAndReconcile(t *testing.T) {
	c := newClient(t)
	c.ok("POST", "/api/rules", map[string]any{"trigger_mode": "forecast", "order_mode": "forecast", "on_insufficient": "partial"}, nil)
	var res struct {
		Result game.AdvanceResult `json:"result"`
		State  game.StateView     `json:"state"`
	}
	c.ok("POST", "/api/sim/generate", map[string]any{"days": 10}, &res)
	if res.Result.DaysClosed != 10 || res.Result.Operations < 500 || res.Result.RulesFired == 0 {
		t.Fatalf("генерация: %+v", res.Result)
	}
	c.reconcileOK()

	// итоги без фильтров = все операции; сумма Δ денег = касса − начальные деньги
	var all game.OpPage
	c.ok("GET", "/api/operations?limit=1", nil, &all)
	if all.Totals.Count != res.State.OpsCount {
		t.Fatalf("итог журнала %d, операций в состоянии %d", all.Totals.Count, res.State.OpsCount)
	}
	if game.StartCash+all.Totals.CashDelta != res.State.Stores[0].Cash {
		t.Fatalf("старт + Δ = %d, касса %d", game.StartCash+all.Totals.CashDelta, res.State.Stores[0].Cash)
	}

	// фильтр по типу и источнику: только автопоставки
	var auto game.OpPage
	c.ok("GET", "/api/operations?type=delivery&source=rule&limit=500", nil, &auto)
	if auto.Totals.Count == 0 || auto.Totals.QtyOut != 0 {
		t.Fatalf("автопоставки: %+v", auto.Totals)
	}
	for _, op := range auto.Items {
		if op.Type != "delivery" || op.Source != "rule" || op.CashDelta >= 0 {
			t.Fatalf("в выборку попало лишнее: %+v", op)
		}
	}

	// фильтр по дням и товару
	var water game.OpPage
	c.ok("GET", "/api/operations?product=water&day_from=3&day_to=4&limit=500", nil, &water)
	for _, op := range water.Items {
		if op.Day < 3 || op.Day > 4 {
			t.Fatalf("операция вне периода: день %d", op.Day)
		}
		found := false
		for _, l := range op.Lines {
			found = found || l.ProductID == "water"
		}
		if !found {
			t.Fatalf("операция #%d без воды", op.ID)
		}
	}

	// поиск по названию товара находит те же операции, что и фильтр
	var search game.OpPage
	c.ok("GET", "/api/operations?q=%D0%92%D0%BE%D0%B4%D0%B0&day_from=3&day_to=4&limit=1", nil, &search) // q=Вода
	if search.Totals.Count < water.Totals.Count {
		t.Fatalf("поиск «Вода» нашёл %d, фильтр — %d", search.Totals.Count, water.Totals.Count)
	}

	// пагинация: страницы не пересекаются и идут от новых к старым
	var p1, p2 game.OpPage
	c.ok("GET", "/api/operations?limit=50&offset=0", nil, &p1)
	c.ok("GET", "/api/operations?limit=50&offset=50", nil, &p2)
	if len(p1.Items) != 50 || len(p2.Items) != 50 || p1.Items[49].ID <= p2.Items[0].ID {
		t.Fatalf("пагинация: %d..%d / %d..%d", p1.Items[0].ID, p1.Items[49].ID, p2.Items[0].ID, p2.Items[49].ID)
	}

	// отчёт за всё время сходится с журналом
	var pnl game.PnL
	c.ok("GET", fmt.Sprintf("/api/report?from=1&to=%d", res.State.Game.Day), nil, &pnl)
	if pnl.Revenue != all.Totals.ByType["sale"] || pnl.CashEnd != res.State.Stores[0].Cash {
		t.Fatalf("отчёт: выручка %d vs %d, касса %d vs %d", pnl.Revenue, all.Totals.ByType["sale"], pnl.CashEnd, res.State.Stores[0].Cash)
	}

	var daily []game.DayStat
	c.ok("GET", "/api/stats/daily", nil, &daily)
	if len(daily) < 10 || daily[len(daily)-1].CashEnd != res.State.Stores[0].Cash {
		t.Fatalf("статистика по дням: %d дней", len(daily))
	}
}

func TestAdaptationConfigResetAndHistory(t *testing.T) {
	c := newClient(t)
	c.ok("POST", "/api/rules", map[string]any{"trigger_mode": "forecast", "order_mode": "forecast", "on_insufficient": "partial"}, nil)
	c.ok("POST", "/api/sim/generate", map[string]any{"days": 5}, nil)

	s := c.state()
	water := item(s, 0, "water")
	if water.Samples != 5 || water.Forecast == water.Initial {
		t.Fatalf("прогноз не обучился: %+v", water)
	}

	var hist []game.AdaptLogRow
	c.ok("GET", "/api/adaptation/history?store=1&product=water", nil, &hist)
	if len(hist) != 5 || hist[4].New != water.Forecast {
		t.Fatalf("история: %d записей", len(hist))
	}
	// каждое изменение объяснимо: new = α·observed + (1−α)·old
	for _, h := range hist {
		want := 0.3*h.Observed + 0.7*h.Old
		if d := want - h.New; d > 0.01 || d < -0.01 {
			t.Fatalf("день %d: %.2f ≠ 0.3×%.0f + 0.7×%.2f", h.Day, h.New, h.Observed, h.Old)
		}
	}

	// параметры: валидация и сохранение
	c.fail("PUT", "/api/adaptation/config", map[string]any{"alpha": 0, "cover_days": 1.5, "safety_days": 0.5, "enabled": true}, http.StatusBadRequest)
	c.fail("PUT", "/api/adaptation/config", map[string]any{"alpha": 0.5, "cover_days": 1, "safety_days": 2, "enabled": true}, http.StatusBadRequest)
	var res withState
	c.ok("PUT", "/api/adaptation/config", map[string]any{"alpha": 0.5, "cover_days": 2, "safety_days": 0.5, "enabled": true}, &res)
	if res.State.AdaptConfig.Alpha != 0.5 || res.State.AdaptConfig.CoverDays != 2 {
		t.Fatalf("параметры не сохранились: %+v", res.State.AdaptConfig)
	}

	// сброс выученного: прогнозы = план, параметры остаются, журнал не меняется
	opsBefore, cashBefore := s.OpsCount, s.Stores[0].Cash
	c.ok("POST", "/api/adaptation/reset", map[string]any{"with_config": false}, &res)
	for _, it := range res.State.Stores[0].Items {
		if it.Forecast != it.Initial || it.Samples != 0 {
			t.Fatalf("%s: прогноз %.2f, план %.2f", it.ProductID, it.Forecast, it.Initial)
		}
	}
	if res.State.AdaptConfig.Alpha != 0.5 {
		t.Fatal("сброс выученного сбросил и параметры")
	}
	if res.State.OpsCount != opsBefore || res.State.Stores[0].Cash != cashBefore {
		t.Fatal("сброс адаптации изменил операции")
	}
	c.ok("GET", "/api/adaptation/history?store=1&product=water", nil, &hist)
	if hist[len(hist)-1].Kind != "reset" {
		t.Fatal("сброс не записан в историю")
	}

	// полный сброс возвращает параметры по умолчанию
	c.ok("POST", "/api/adaptation/reset", map[string]any{"with_config": true}, &res)
	if res.State.AdaptConfig != game.DefaultAdaptConfig {
		t.Fatalf("параметры: %+v", res.State.AdaptConfig)
	}
	c.reconcileOK()
}

func TestEventsShowAutomation(t *testing.T) {
	c := newClient(t)
	c.ok("POST", "/api/rules", map[string]any{"product_id": "water", "trigger_mode": "fixed", "threshold": 5, "order_mode": "upto", "qty": 30, "on_insufficient": "skip"}, nil)

	var ev []game.EventView
	c.ok("GET", "/api/events?kind=rule_fired", nil, &ev)
	// в событии видно почему (на полке, в пути, порог) и когда приедет
	if len(ev) != 1 || ev[0].OpID == nil || !strings.Contains(ev[0].Text, "на полке 0, в пути 0, порог 5") || !strings.Contains(ev[0].Text, "приедет") {
		t.Fatalf("событие срабатывания: %+v", ev)
	}
	// приезд машины — отдельное событие с остатком до/после
	c.ok("POST", "/api/sim/advance", map[string]any{"hours": game.Stages[0].LeadHours}, nil)
	c.ok("GET", "/api/events?kind=delivery_arrived", nil, &ev)
	if len(ev) != 1 || !strings.Contains(ev[0].Text, "0 → 30") {
		t.Fatalf("событие приезда: %+v", ev)
	}
	// after: только новые события
	var all []game.EventView
	c.ok("GET", "/api/events", nil, &all)
	var newer []game.EventView
	c.ok("GET", fmt.Sprintf("/api/events?after=%d", all[0].ID), nil, &newer)
	if len(newer) != 0 {
		t.Fatalf("after=последний вернул %d событий", len(newer))
	}
}

func TestFullProgressionThroughAPI(t *testing.T) {
	c := newClient(t)
	c.ok("POST", "/api/rules", map[string]any{"trigger_mode": "forecast", "order_mode": "forecast", "on_insufficient": "partial"}, nil)

	allOK := func(s game.StateView) bool {
		for _, r := range s.Requirements {
			if !r.OK {
				return false
			}
		}
		return true
	}
	for i := 0; i < 60; i++ {
		s := c.state()
		if s.Game.Stage == 3 {
			break
		}
		if allOK(s) {
			c.ok("POST", "/api/upgrade", map[string]any{"location": "station", "name": "Магазин на вокзале"}, nil)
			continue
		}
		c.ok("POST", "/api/sim/generate", map[string]any{"days": 1}, nil)
	}
	s := c.state()
	if s.Game.Stage != 3 || len(s.Stores) != 2 || s.Stores[1].Name != "Магазин на вокзале" {
		t.Fatalf("не стали сетью: этап %d, точек %d", s.Game.Stage, len(s.Stores))
	}
	if len(s.Stores[1].Items) != 14 {
		t.Fatalf("в филиале %d товаров, ожидали 14", len(s.Stores[1].Items))
	}

	// тот же район второй раз — нельзя
	e := c.fail("POST", "/api/branches", map[string]any{"from_store": 1, "location": "station"}, http.StatusBadRequest)
	if !strings.Contains(e.Error, "уже есть точка") {
		t.Fatalf("ошибка: %s", e.Error)
	}

	// перевод между точками: сумма денег сети не меняется
	total := s.TotalCash
	var res withState
	c.ok("POST", "/api/transfer", map[string]any{"from": 1, "to": 2, "amount": 100000}, &res)
	if res.State.TotalCash != total {
		t.Fatalf("перевод изменил деньги сети: %d → %d", total, res.State.TotalCash)
	}
	var tr game.OpPage
	c.ok("GET", "/api/operations?type=transfer_out,transfer_in", nil, &tr)
	if tr.Totals.CashDelta != 0 {
		t.Fatalf("переводы в сумме дают %d", tr.Totals.CashDelta)
	}

	c.ok("POST", "/api/sim/generate", map[string]any{"days": 5}, nil)
	c.reconcileOK()
}

func TestNewGameWipesEverything(t *testing.T) {
	c := newClient(t)
	c.ok("POST", "/api/stores/1/order", map[string]any{"product_id": "water", "qty": 10}, nil)
	c.ok("POST", "/api/rules", map[string]any{"trigger_mode": "fixed", "threshold": 1, "order_mode": "fixed", "qty": 5, "on_insufficient": "skip"}, nil)
	var res withState
	c.ok("POST", "/api/game/new", map[string]any{"seed": 7}, &res)
	if res.State.OpsCount != 0 || len(res.State.Rules) != 0 || res.State.Stores[0].Cash != game.StartCash || res.State.Game.Seed != 7 {
		t.Fatalf("новая игра не с нуля: %+v", res.State.Game)
	}
}
