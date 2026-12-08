package game

import (
	"errors"
	"fmt"
	"math"
)

var ErrBadRequest = errors.New("некорректный запрос")

// OpResult — что изменила операция (для ответа игроку).
type OpResult struct {
	OpID int64 `json:"op_id"`
}

// Order — ручной заказ у поставщика. Товар приедет через несколько рабочих часов
// (см. orders.go); сумма «товар + доставка» резервируется в кассе до приезда.
// Если свободных денег не хватает — заказ не оформляется, ничего не меняется,
// игрок получает объяснение, сколько не хватает.
func (e *Engine) Order(storeID int64, productID string, qty int64) (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var id int64
	err := e.do(func(t *txn) error {
		var err error
		_, id, err = t.placeOrder(storeID, productID, qty, SrcPlayer, nil, nil, 0)
		return err
	})
	return id, err
}

// Sell — ручная продажа у прилавка по текущей цене.
func (e *Engine) Sell(storeID int64, productID string, qty int64) (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var id int64
	err := e.do(func(t *txn) error {
		s := t.st.store(storeID)
		if s == nil {
			return userErr(ErrNotFound, "магазин не найден")
		}
		it := s.Stock[productID]
		p, ok := ProductByID(productID)
		if it == nil || !ok {
			return userErr(ErrNotFound, "товар недоступен")
		}
		if qty <= 0 {
			return userErr(ErrBadRequest, "количество должно быть больше нуля")
		}
		if it.Qty < qty {
			return userErr(ErrInsufficientStock, "нельзя продать %d × %s: на полке только %d. Продажа не проведена.", qty, p.Name, it.Qty)
		}
		amount := qty * it.Price
		var err error
		id, err = t.post(&Op{
			StoreID: storeID, Type: OpSale, Source: SrcPlayer, CashDelta: amount, Amount: amount, COGS: qty * it.AvgCost,
			Note:  fmt.Sprintf("Продажа у прилавка: %s × %d", p.Name, qty),
			Lines: []Line{{ProductID: productID, Qty: qty, QtyDelta: -qty, UnitPrice: it.Price, UnitCost: it.AvgCost, Amount: amount}},
		})
		if err != nil {
			return err
		}
		return t.runRules(storeID, []string{productID})
	})
	return id, err
}

// SetPrice меняет розничную цену. Проведённые продажи не меняются.
func (e *Engine) SetPrice(storeID int64, productID string, price int64) (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var id int64
	err := e.do(func(t *txn) error {
		s := t.st.store(storeID)
		if s == nil || s.Stock[productID] == nil {
			return userErr(ErrNotFound, "товар не найден")
		}
		p, _ := ProductByID(productID)
		if price < p.BuyPrice/2 || price > p.BasePrice*5 {
			return userErr(ErrBadRequest, "цена должна быть от %s до %s", FormatRub(p.BuyPrice/2), FormatRub(p.BasePrice*5))
		}
		it := s.Stock[productID]
		old := it.Price
		it.Price = price
		it.dirty = true
		// статистика конверсии относилась к старой цене — начинаем копить заново
		if a := t.st.Adapt[AdaptKey{storeID, productID}]; a != nil {
			a.ConvPrice, a.ConvWanted, a.ConvBought, a.dirty = price, 0, 0, true
		}
		var err error
		id, err = t.post(&Op{
			StoreID: storeID, Type: OpPriceChange, Source: SrcPlayer,
			Note:  fmt.Sprintf("Цена %s: %s → %s", p.Name, FormatRub(old), FormatRub(price)),
			Meta:  map[string]any{"old_price": old, "new_price": price},
			Lines: []Line{{ProductID: productID, UnitPrice: price}},
		})
		return err
	})
	return id, err
}

// Withdraw — владелец забирает деньги из кассы себе. Это НЕ расход бизнеса:
// касса уменьшается, личный кошелёк растёт, результат периода не меняется.
func (e *Engine) Withdraw(storeID int64, amount int64) (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var id int64
	err := e.do(func(t *txn) error {
		if amount <= 0 {
			return userErr(ErrBadRequest, "сумма должна быть больше нуля")
		}
		var err error
		id, err = t.post(&Op{StoreID: storeID, Type: OpWithdrawal, Source: SrcPlayer,
			CashDelta: -amount, Amount: amount, OwnerDelta: amount, Note: "Владелец забрал деньги себе"})
		return err
	})
	return id, err
}

// Deposit — владелец вкладывает личные деньги обратно в кассу (например, при кассовом разрыве).
func (e *Engine) Deposit(storeID int64, amount int64) (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var id int64
	err := e.do(func(t *txn) error {
		if amount <= 0 {
			return userErr(ErrBadRequest, "сумма должна быть больше нуля")
		}
		var err error
		id, err = t.post(&Op{StoreID: storeID, Type: OpDeposit, Source: SrcPlayer,
			CashDelta: amount, Amount: amount, OwnerDelta: -amount, Note: "Владелец вложил личные деньги"})
		return err
	})
	return id, err
}

// Transfer — перевод денег между точками сети (две операции, сумма по сети не меняется).
func (e *Engine) Transfer(from, to int64, amount int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.do(func(t *txn) error {
		if t.st.Game.Stage < 3 {
			return userErr(ErrBadRequest, "переводы доступны на этапе «Торговая сеть»")
		}
		return t.transfer(from, to, amount, "Перевод")
	})
}

func (t *txn) transfer(from, to int64, amount int64, label string) error {
	if from == to || amount <= 0 {
		return userErr(ErrBadRequest, "некорректный перевод")
	}
	sf, st := t.st.store(from), t.st.store(to)
	if sf == nil || st == nil {
		return userErr(ErrNotFound, "магазин не найден")
	}
	meta := map[string]any{"from": from, "to": to}
	if _, err := t.post(&Op{StoreID: from, Type: OpTransferOut, Source: SrcPlayer, CashDelta: -amount, Amount: amount,
		Note: fmt.Sprintf("%s → %s", label, st.Name), Meta: meta}); err != nil {
		return err
	}
	_, err := t.post(&Op{StoreID: to, Type: OpTransferIn, Source: SrcPlayer, CashDelta: amount, Amount: amount,
		Note: fmt.Sprintf("%s ← %s", label, sf.Name), Meta: meta})
	return err
}

// Requirement — одно условие перехода на следующий этап.
type Requirement struct {
	Label   string `json:"label"`
	Current int64  `json:"current"`
	Target  int64  `json:"target"`
	Money   bool   `json:"money"`
	OK      bool   `json:"ok"`
}

// Requirements возвращает условия перехода на следующий этап (или открытия филиала на этапе 3).
func (e *Engine) requirements() ([]Requirement, error) {
	st := e.st
	main := st.Stores[0]
	switch st.Game.Stage {
	case 1:
		var revenue int64
		if err := e.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM operations WHERE type='sale'`).Scan(&revenue); err != nil {
			return nil, err
		}
		next := StageByLevel(2)
		return []Requirement{
			{Label: "Выручка ларька за всё время", Current: revenue, Target: ReqStoreRevenue, Money: true, OK: revenue >= ReqStoreRevenue},
			{Label: "Игровой день", Current: int64(st.Game.Day), Target: ReqStoreDay, OK: st.Game.Day >= ReqStoreDay},
			{Label: "Деньги в кассе: переезд + 10 000 ₽ на первые закупки", Current: main.Cash, Target: next.UpgradeCost + StoreWorkingCapital, Money: true,
				OK: main.Cash >= next.UpgradeCost+StoreWorkingCapital},
		}, nil
	case 2:
		pnl, err := e.report(nil, st.Game.Day-7, st.Game.Day-1)
		if err != nil {
			return nil, err
		}
		next := StageByLevel(3)
		need := next.UpgradeCost + next.BranchCapital
		return []Requirement{
			{Label: "Результат за последние 7 полных дней", Current: pnl.Result, Target: ReqChainProfit7, Money: true, OK: pnl.Result >= ReqChainProfit7},
			{Label: "Деньги в кассе: открытие филиала + стартовый капитал", Current: main.Cash, Target: need, Money: true, OK: main.Cash >= need},
		}, nil
	default:
		next := StageByLevel(3)
		need := next.UpgradeCost + next.BranchCapital
		var best int64
		for _, s := range st.Stores {
			if s.Cash > best {
				best = s.Cash
			}
		}
		return []Requirement{
			{Label: "Точек в сети", Current: int64(len(st.Stores)), Target: int64(next.MaxStores), OK: len(st.Stores) < next.MaxStores},
			{Label: "Деньги в кассе одной из точек на новый филиал", Current: best, Target: need, Money: true, OK: best >= need},
		}, nil
	}
}

// Upgrade — переход на следующий этап.
// Ларёк → Магазин: инвестиция из кассы (это не операционный расход, в результат периода не входит).
// Магазин → Сеть: открывается первый филиал (см. OpenBranch).
func (e *Engine) Upgrade(branchName, locationID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	reqs, err := e.requirements()
	if err != nil {
		return err
	}
	if e.st.Game.Stage >= 3 {
		return userErr(ErrBadRequest, "вы уже управляете сетью — открывайте новые филиалы")
	}
	for _, r := range reqs {
		if !r.OK {
			return userErr(ErrBadRequest, "условие не выполнено: %s", r.Label)
		}
	}
	return e.do(func(t *txn) error {
		main := t.st.Stores[0]
		switch t.st.Game.Stage {
		case 1:
			next := StageByLevel(2)
			opID, err := t.post(&Op{StoreID: main.ID, Type: OpInvestment, Source: SrcPlayer, CashDelta: -next.UpgradeCost,
				Amount: next.UpgradeCost, Note: "Переезд из ларька в магазин"})
			if err != nil {
				return err
			}
			t.st.Game.Stage = 2
			main.Name = "Магазин у остановки"
			main.dirty = true
			if err := t.rescaleForStage(1, 2); err != nil {
				return err
			}
			if err := t.addStageProducts(); err != nil {
				return err
			}
			return t.event("stage_up", &main.ID, &opID, nil, "Ларёк вырос в магазин! Новые товары, больше покупателей, правила автоматизации. Теперь есть продавец и аренда выше.", nil)
		case 2:
			// Сначала филиал (деньги проверены условиями перехода), и только потом новые
			// товары: иначе правила автозаказа сразу потратят кассу на них.
			t.st.Game.Stage = 3
			if err := t.event("stage_up", nil, nil, nil, "Магазин стал торговой сетью! Открыт первый филиал, доступны новые товары и переводы между точками.", nil); err != nil {
				return err
			}
			if err := t.rescaleForStage(2, 3); err != nil {
				return err
			}
			if err := t.openBranch(main.ID, branchName, locationID); err != nil {
				return err
			}
			return t.addStageProducts()
		}
		return nil
	})
}

func (t *txn) addStageProducts() error {
	for _, s := range t.st.Stores {
		if err := insertStockRows(t.tx, s.ID, s.Location, t.st.Game.Stage); err != nil {
			return err
		}
	}
	if err := t.reloadStockAndAdapt(); err != nil {
		return err
	}
	return t.runRulesAll()
}

// reloadStockAndAdapt подтягивает новые строки stock/adaptation, добавленные в этой транзакции.
func (t *txn) reloadStockAndAdapt() error {
	rows, err := t.tx.Query(`SELECT store_id, product_id, qty, price, avg_cost FROM stock`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sid int64
		it := &StockItem{}
		if err := rows.Scan(&sid, &it.ProductID, &it.Qty, &it.Price, &it.AvgCost); err != nil {
			return err
		}
		if s := t.st.store(sid); s != nil && s.Stock[it.ProductID] == nil {
			s.Stock[it.ProductID] = it
		}
	}
	rows2, err := t.tx.Query(`SELECT store_id, product_id, forecast, initial, samples, last_observed, conv_price, conv_wanted, conv_bought FROM adaptation`)
	if err != nil {
		return err
	}
	defer rows2.Close()
	for rows2.Next() {
		a := &AdaptRow{}
		if err := rows2.Scan(&a.StoreID, &a.ProductID, &a.Forecast, &a.Initial, &a.Samples, &a.LastObserved, &a.ConvPrice, &a.ConvWanted, &a.ConvBought); err != nil {
			return err
		}
		k := AdaptKey{a.StoreID, a.ProductID}
		if t.st.Adapt[k] == nil {
			t.st.Adapt[k] = a
		}
	}
	return nil
}

// OpenBranch — открыть филиал на этапе «Сеть»: инвестиция + перевод стартового капитала.
func (e *Engine) OpenBranch(fromStore int64, name, locationID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.st.Game.Stage < 3 {
		return userErr(ErrBadRequest, "филиалы открываются на этапе «Торговая сеть»")
	}
	return e.do(func(t *txn) error { return t.openBranch(fromStore, name, locationID) })
}

func (t *txn) openBranch(fromStore int64, name, locationID string) error {
	stage := StageByLevel(3)
	if len(t.st.Stores) >= stage.MaxStores {
		return userErr(ErrBadRequest, "в сети уже максимум точек (%d)", stage.MaxStores)
	}
	loc, ok := LocationByID(locationID)
	if !ok || loc.ID == "stop" {
		return userErr(ErrBadRequest, "выберите район для филиала")
	}
	for _, s := range t.st.Stores {
		if s.Location == loc.ID {
			return userErr(ErrBadRequest, "в районе «%s» уже есть точка", loc.Name)
		}
	}
	src := t.st.store(fromStore)
	if src == nil {
		return userErr(ErrNotFound, "магазин не найден")
	}
	need := stage.UpgradeCost + stage.BranchCapital
	if src.Cash < need {
		return userErr(ErrInsufficientFunds, "для филиала нужно %s в кассе «%s» (открытие %s + стартовый капитал %s), есть %s",
			FormatRub(need), src.Name, FormatRub(stage.UpgradeCost), FormatRub(stage.BranchCapital), FormatRub(src.Cash))
	}
	if name == "" {
		name = "Магазин: " + loc.Name
	}
	opID, err := t.post(&Op{StoreID: src.ID, Type: OpInvestment, Source: SrcPlayer, CashDelta: -stage.UpgradeCost,
		Amount: stage.UpgradeCost, Note: "Открытие филиала: " + name})
	if err != nil {
		return err
	}
	res, err := t.tx.Exec(`INSERT INTO stores(name, location, cash, initial_cash, opened_day) VALUES (?, ?, 0, 0, ?)`, name, loc.ID, t.st.Game.Day)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	t.st.Stores = append(t.st.Stores, &Store{ID: id, Name: name, Location: loc.ID, OpenedDay: t.st.Game.Day, Stock: map[string]*StockItem{}})
	if err := insertStockRows(t.tx, id, loc.ID, t.st.Game.Stage); err != nil {
		return err
	}
	if err := t.reloadStockAndAdapt(); err != nil {
		return err
	}
	if err := t.transfer(src.ID, id, stage.BranchCapital, "Стартовый капитал филиала"); err != nil {
		return err
	}
	// Правила «для всех магазинов» сразу заполняют полки нового филиала.
	pids := make([]string, 0, len(Catalog))
	for _, p := range Catalog {
		if p.Stage <= t.st.Game.Stage {
			pids = append(pids, p.ID)
		}
	}
	if err := t.runRules(id, pids); err != nil {
		return err
	}
	return t.event("branch_opened", &id, &opID, nil, fmt.Sprintf("Открыт филиал «%s» (%s). %s.", name, loc.Name, loc.Hint), nil)
}

// --- Правила автоматизации ---

type RuleInput struct {
	StoreID        *int64  `json:"store_id"`
	ProductID      *string `json:"product_id"`
	Enabled        *bool   `json:"enabled"`
	TriggerMode    string  `json:"trigger_mode"`
	Threshold      int64   `json:"threshold"`
	OrderMode      string  `json:"order_mode"`
	Qty            int64   `json:"qty"`
	OnInsufficient string  `json:"on_insufficient"`
}

func (e *Engine) validateRule(in *RuleInput) error {
	if in.TriggerMode != "fixed" && in.TriggerMode != "forecast" {
		return userErr(ErrBadRequest, "условие: fixed или forecast")
	}
	if in.OrderMode != "fixed" && in.OrderMode != "upto" && in.OrderMode != "forecast" {
		return userErr(ErrBadRequest, "объём заказа: fixed, upto или forecast")
	}
	if in.OnInsufficient != "skip" && in.OnInsufficient != "partial" {
		return userErr(ErrBadRequest, "при нехватке денег: skip или partial")
	}
	if in.TriggerMode == "fixed" && in.Threshold < 0 {
		return userErr(ErrBadRequest, "порог не может быть отрицательным")
	}
	if in.OrderMode != "forecast" && in.Qty <= 0 {
		return userErr(ErrBadRequest, "укажите количество")
	}
	// store_id = nil — правило действует во всех точках, включая будущие филиалы.
	if in.StoreID != nil && e.st.store(*in.StoreID) == nil {
		return userErr(ErrNotFound, "магазин не найден")
	}
	if in.ProductID != nil {
		if p, ok := ProductByID(*in.ProductID); !ok || p.Stage > e.st.Game.Stage {
			return userErr(ErrNotFound, "товар недоступен")
		}
	}
	return nil
}

func (e *Engine) CreateRule(in RuleInput) (*Rule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.validateRule(&in); err != nil {
		return nil, err
	}
	if max := StageByLevel(e.st.Game.Stage).MaxRules; len(e.st.Rules) >= max {
		return nil, userErr(ErrBadRequest, "на этапе «%s» можно не больше %d правил — развивайте бизнес", StageByLevel(e.st.Game.Stage).Name, max)
	}
	var r *Rule
	err := e.do(func(t *txn) error {
		res, err := t.tx.Exec(`INSERT INTO rules(store_id, product_id, enabled, trigger_mode, threshold, order_mode, qty, on_insufficient, created_day) VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?)`,
			in.StoreID, in.ProductID, in.TriggerMode, in.Threshold, in.OrderMode, in.Qty, in.OnInsufficient, t.st.Game.Day)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		r = &Rule{ID: id, StoreID: in.StoreID, ProductID: in.ProductID, Enabled: true, TriggerMode: in.TriggerMode, Threshold: in.Threshold,
			OrderMode: in.OrderMode, Qty: in.Qty, OnInsufficient: in.OnInsufficient, CreatedDay: t.st.Game.Day}
		t.st.Rules = append(t.st.Rules, r)
		if err := t.event("rule_created", in.StoreID, nil, &id, "Создано правило #"+fmt.Sprint(id)+": "+DescribeRule(r), nil); err != nil {
			return err
		}
		// сразу проверим правило — вдруг остаток уже ниже порога
		return t.runRulesAll()
	})
	return r, err
}

func (e *Engine) UpdateRule(id int64, in RuleInput) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.validateRule(&in); err != nil {
		return err
	}
	return e.do(func(t *txn) error {
		var r *Rule
		for _, x := range t.st.Rules {
			if x.ID == id {
				r = x
			}
		}
		if r == nil {
			return userErr(ErrNotFound, "правило не найдено")
		}
		enabled := r.Enabled
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		if _, err := t.tx.Exec(`UPDATE rules SET store_id=?, product_id=?, enabled=?, trigger_mode=?, threshold=?, order_mode=?, qty=?, on_insufficient=? WHERE id=?`,
			in.StoreID, in.ProductID, enabled, in.TriggerMode, in.Threshold, in.OrderMode, in.Qty, in.OnInsufficient, id); err != nil {
			return err
		}
		r.StoreID, r.ProductID, r.Enabled = in.StoreID, in.ProductID, enabled
		r.TriggerMode, r.Threshold, r.OrderMode, r.Qty, r.OnInsufficient = in.TriggerMode, in.Threshold, in.OrderMode, in.Qty, in.OnInsufficient
		if err := t.event("rule_updated", in.StoreID, nil, &id, "Изменено правило #"+fmt.Sprint(id)+": "+DescribeRule(r), nil); err != nil {
			return err
		}
		return t.runRulesAll()
	})
}

func (e *Engine) DeleteRule(id int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.do(func(t *txn) error {
		idx := -1
		for i, x := range t.st.Rules {
			if x.ID == id {
				idx = i
			}
		}
		if idx < 0 {
			return userErr(ErrNotFound, "правило не найдено")
		}
		if _, err := t.tx.Exec(`DELETE FROM rules WHERE id=?`, id); err != nil {
			return err
		}
		t.st.Rules = append(t.st.Rules[:idx], t.st.Rules[idx+1:]...)
		return t.event("rule_deleted", nil, nil, &id, fmt.Sprintf("Правило #%d удалено", id), nil)
	})
}

func DescribeRule(r *Rule) string {
	prod := "любой товар"
	if r.ProductID != nil {
		if p, ok := ProductByID(*r.ProductID); ok {
			prod = p.Name
		}
	}
	var cond string
	if r.TriggerMode == "forecast" {
		cond = "остаток меньше прогноза на страховой запас"
	} else {
		cond = fmt.Sprintf("остаток ≤ %d", r.Threshold)
	}
	var act string
	switch r.OrderMode {
	case "upto":
		act = fmt.Sprintf("дозаказать до %d шт", r.Qty)
	case "forecast":
		act = "заказать по прогнозу спроса"
	default:
		act = fmt.Sprintf("заказать %d шт", r.Qty)
	}
	ins := "если денег мало — пропустить"
	if r.OnInsufficient == "partial" {
		ins = "если денег мало — заказать сколько хватит"
	}
	return fmt.Sprintf("%s: если %s → %s; %s", prod, cond, act, ins)
}

func ceil(f float64) int64 { return int64(math.Ceil(f - 1e-9)) }
