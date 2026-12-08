package game

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// Заказы поставщику.
//
// Заказ оформляется сразу, но товар приезжает через LeadHours рабочих часов
// (ночью время не идёт: заказ в 21:00 приедет утром). Пока заказ в пути:
//   - касса не меняется, но сумма «товар + доставка» зарезервирована: её нельзя
//     потратить на другой заказ;
//   - товар «в пути» учитывается правилами автозаказа, чтобы не заказать его повторно.
// Когда машина приезжает, проводятся две операции: «Поставка» (запас +, деньги −
// за товар) и расход «Доставка» (фиксированная плата за машину).
// Если к приезду денег не хватает (например, владелец забрал их себе или аренда
// увела кассу в минус), поставщик уезжает: записывается отказ, запас и касса не меняются.

type PendingOrder struct {
	ID         int64          `json:"id"`
	StoreID    int64          `json:"store_id"`
	ProductID  string         `json:"product_id"`
	Qty        int64          `json:"qty"`
	UnitCost   int64          `json:"unit_cost"`
	Fee        int64          `json:"fee"`
	Source     string         `json:"source"`
	RuleID     *int64         `json:"rule_id"`
	PlacedDay  int            `json:"placed_day"`
	PlacedHour int            `json:"placed_hour"`
	ArriveTick int64          `json:"-"`
	ArriveDay  int            `json:"arrive_day"`
	ArriveHour int            `json:"arrive_hour"`
	Meta       map[string]any `json:"-"`
}

func (o *PendingOrder) Total() int64 { return o.Qty*o.UnitCost + o.Fee }

const hoursPerDay = CloseHour - OpenHour

// tickOf — номер рабочего часа с начала игры (день 1, 08:00 → 0).
func tickOf(day, hour int) int64 { return int64(day-1)*hoursPerDay + int64(hour-OpenHour) }

func dayHourOf(tick int64) (int, int) {
	return int(tick/hoursPerDay) + 1, int(tick%hoursPerDay) + OpenHour
}

func (st *State) nowTick() int64 { return tickOf(st.Game.Day, st.Game.Hour) }

// Reserved — сколько денег магазина зарезервировано под заказы в пути.
func (st *State) Reserved(storeID int64) int64 {
	var sum int64
	for _, o := range st.Orders {
		if o.StoreID == storeID {
			sum += o.Total()
		}
	}
	return sum
}

// InTransit — сколько штук товара едет в магазин.
func (st *State) InTransit(storeID int64, pid string) int64 {
	var q int64
	for _, o := range st.Orders {
		if o.StoreID == storeID && o.ProductID == pid {
			q += o.Qty
		}
	}
	return q
}

func loadOrders(db *sql.DB) ([]*PendingOrder, error) {
	rows, err := db.Query(`SELECT id, store_id, product_id, qty, unit_cost, fee, source, rule_id, placed_day, placed_hour, arrive_tick, meta
		FROM orders WHERE status = 'pending' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*PendingOrder
	for rows.Next() {
		o := &PendingOrder{}
		var rid sql.NullInt64
		var meta string
		if err := rows.Scan(&o.ID, &o.StoreID, &o.ProductID, &o.Qty, &o.UnitCost, &o.Fee, &o.Source, &rid, &o.PlacedDay, &o.PlacedHour, &o.ArriveTick, &meta); err != nil {
			return nil, err
		}
		if rid.Valid {
			o.RuleID = &rid.Int64
		}
		json.Unmarshal([]byte(meta), &o.Meta)
		o.ArriveDay, o.ArriveHour = dayHourOf(o.ArriveTick)
		out = append(out, o)
	}
	return out, nil
}

// placeOrder оформляет заказ. keepFree — сколько денег сверх резерва заказов
// нельзя трогать (правила держат резерв на аренду и зарплату; игрок — нет).
func (t *txn) placeOrder(storeID int64, pid string, qty int64, src string, ruleID *int64, meta map[string]any, keepFree int64) (*PendingOrder, int64, error) {
	s := t.st.store(storeID)
	if s == nil {
		return nil, 0, userErr(ErrNotFound, "магазин не найден")
	}
	p, ok := ProductByID(pid)
	if !ok || s.Stock[pid] == nil {
		return nil, 0, userErr(ErrNotFound, "товар недоступен на этом этапе")
	}
	if qty <= 0 {
		return nil, 0, userErr(ErrBadRequest, "количество должно быть больше нуля")
	}
	stage := StageByLevel(t.st.Game.Stage)
	onHand, transit := s.Stock[pid].Qty, t.st.InTransit(storeID, pid)
	if free := stage.Capacity - onHand - transit; qty > free {
		return nil, 0, userErr(ErrBadRequest, "на полке место только для %d шт: вместимость %d, на полке %d, в пути %d", max(free, 0), stage.Capacity, onHand, transit)
	}
	cost := qty * p.BuyPrice
	total := cost + stage.DeliveryFee
	reserved := t.st.Reserved(storeID)
	available := s.Cash - reserved - keepFree
	if total > available {
		msg := fmt.Sprintf("не хватает денег: партия %d × %s стоит %s + доставка %s = %s, в кассе %s",
			qty, p.Name, FormatRub(cost), FormatRub(stage.DeliveryFee), FormatRub(total), FormatRub(s.Cash))
		if reserved > 0 {
			msg += fmt.Sprintf(", из них %s зарезервировано под заказы в пути", FormatRub(reserved))
		}
		if keepFree > 0 {
			msg += fmt.Sprintf(", %s — резерв на аренду и зарплату", FormatRub(keepFree))
		}
		msg += fmt.Sprintf(" (не хватает %s). Заказ не оформлен — деньги и остатки не изменились.", FormatRub(total-max(available, 0)))
		return nil, 0, userErr(ErrInsufficientFunds, "%s", msg)
	}

	now := t.st.nowTick()
	o := &PendingOrder{StoreID: storeID, ProductID: pid, Qty: qty, UnitCost: p.BuyPrice, Fee: stage.DeliveryFee, Source: src, RuleID: ruleID,
		PlacedDay: t.st.Game.Day, PlacedHour: t.st.Game.Hour, ArriveTick: now + int64(stage.LeadHours), Meta: meta}
	o.ArriveDay, o.ArriveHour = dayHourOf(o.ArriveTick)
	metaJSON, _ := json.Marshal(meta)
	if meta == nil {
		metaJSON = []byte("{}")
	}
	res, err := t.tx.Exec(`INSERT INTO orders(store_id, product_id, qty, unit_cost, fee, source, rule_id, placed_day, placed_hour, arrive_tick, meta)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, storeID, pid, qty, p.BuyPrice, o.Fee, src, ruleID, o.PlacedDay, o.PlacedHour, o.ArriveTick, string(metaJSON))
	if err != nil {
		return nil, 0, err
	}
	o.ID, _ = res.LastInsertId()

	opMeta := map[string]any{"order_id": o.ID, "arrive_day": o.ArriveDay, "arrive_hour": o.ArriveHour, "fee": o.Fee,
		"reserved_after": reserved + total, "in_transit_before": transit}
	for k, v := range meta {
		opMeta[k] = v
	}
	who := "Заказ"
	if src == SrcRule && ruleID != nil {
		who = fmt.Sprintf("Автозаказ (правило #%d)", *ruleID)
	}
	opID, err := t.post(&Op{
		StoreID: storeID, Type: OpOrderPlaced, Source: src, RuleID: ruleID, Amount: total, Meta: opMeta,
		Note: fmt.Sprintf("%s #%d: %s × %d, приедет к %s (оплата %s при приёмке)", who, o.ID, p.Name, qty,
			fmtTime(o.ArriveDay, o.ArriveHour), FormatRub(total)),
		Lines: []Line{{ProductID: pid, Qty: qty, UnitPrice: p.BuyPrice, UnitCost: p.BuyPrice, Amount: cost, Reason: "в пути"}},
	})
	if err != nil {
		return nil, 0, err
	}
	if _, err := t.tx.Exec(`UPDATE orders SET placed_op_id = ? WHERE id = ?`, opID, o.ID); err != nil {
		return nil, 0, err
	}
	t.st.Orders = append(t.st.Orders, o)
	return o, opID, nil
}

func fmtTime(day, hour int) string {
	if day == 0 {
		return fmt.Sprintf("%02d:00", hour)
	}
	return fmt.Sprintf("дню %d, %02d:00", day, hour)
}

// receiveDue принимает все заказы, которые к текущему часу должны приехать.
func (t *txn) receiveDue() error {
	now := t.st.nowTick()
	var keep []*PendingOrder
	var due []*PendingOrder
	for _, o := range t.st.Orders {
		if o.ArriveTick <= now {
			due = append(due, o)
		} else {
			keep = append(keep, o)
		}
	}
	t.st.Orders = keep
	for _, o := range due {
		if err := t.receive(o); err != nil {
			return err
		}
	}
	return nil
}

func (t *txn) receive(o *PendingOrder) error {
	s := t.st.store(o.StoreID)
	p, _ := ProductByID(o.ProductID)
	it := s.Stock[o.ProductID]
	cost := o.Qty * o.UnitCost
	total := cost + o.Fee
	sid := o.StoreID
	label := fmt.Sprintf("заказ #%d", o.ID)
	if o.RuleID != nil {
		label += fmt.Sprintf(" (правило #%d)", *o.RuleID)
	}

	if s.Cash < total {
		// К приезду денег не хватило: поставщик уезжает, ничего не меняется.
		opID, err := t.post(&Op{
			StoreID: o.StoreID, Type: OpOrderReject, Source: SrcSystem, RuleID: o.RuleID, Amount: total,
			Meta: map[string]any{"order_id": o.ID, "cash": s.Cash, "need": total},
			Note: fmt.Sprintf("Поставщик уехал: %s %s × %d — к приезду нужно %s, в кассе %s", label, p.Name, o.Qty, FormatRub(total), FormatRub(s.Cash)),
			Lines: []Line{{ProductID: o.ProductID, Qty: o.Qty, UnitPrice: o.UnitCost, UnitCost: o.UnitCost, Amount: cost,
				Reason: "к приезду не хватило денег"}},
		})
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(`UPDATE orders SET status='rejected', done_op_id=? WHERE id=?`, opID, o.ID); err != nil {
			return err
		}
		return t.event("delivery_rejected", &sid, &opID, o.RuleID,
			fmt.Sprintf("Поставщик уехал ни с чем: %s — %s × %d. Нужно %s, в кассе %s. Остатки и деньги не изменились.",
				label, p.Name, o.Qty, FormatRub(total), FormatRub(s.Cash)), nil)
	}

	stockBefore, cashBefore := it.Qty, s.Cash
	meta := map[string]any{"order_id": o.ID, "placed_day": o.PlacedDay, "placed_hour": o.PlacedHour}
	for k, v := range o.Meta {
		meta[k] = v
	}
	note := fmt.Sprintf("Поставка по заказу #%d: %s × %d", o.ID, p.Name, o.Qty)
	if o.RuleID != nil {
		note = fmt.Sprintf("Автопоставка (правило #%d, заказ #%d): %s × %d", *o.RuleID, o.ID, p.Name, o.Qty)
	}
	opID, err := t.post(&Op{
		StoreID: o.StoreID, Type: OpDelivery, Source: o.Source, RuleID: o.RuleID,
		CashDelta: -cost, Amount: cost, Note: note, Meta: meta,
		Lines: []Line{{ProductID: o.ProductID, Qty: o.Qty, QtyDelta: o.Qty, UnitPrice: o.UnitCost, UnitCost: o.UnitCost, Amount: cost}},
	})
	if err != nil {
		return err
	}
	if o.Fee > 0 {
		if _, err := t.post(&Op{
			StoreID: o.StoreID, Type: OpExpense, Source: SrcSystem, RuleID: o.RuleID, CashDelta: -o.Fee, Amount: o.Fee,
			Note: fmt.Sprintf("Доставка заказа #%d", o.ID), Meta: map[string]any{"kind": "delivery_fee", "order_id": o.ID},
		}); err != nil {
			return err
		}
	}
	if _, err := t.tx.Exec(`UPDATE orders SET status='delivered', done_op_id=? WHERE id=?`, opID, o.ID); err != nil {
		return err
	}
	if t.keepVis {
		rid := int64(0)
		if o.RuleID != nil {
			rid = *o.RuleID
		}
		t.visits = append(t.visits, Visit{Kind: "delivery", StoreID: o.StoreID, RuleID: rid,
			Bought: []VisitLine{{ProductID: o.ProductID, Qty: o.Qty}}, Amount: total})
	}
	return t.event("delivery_arrived", &sid, &opID, o.RuleID,
		fmt.Sprintf("Приехала поставка: %s — %s × %d. Остаток %d → %d, касса %s → %s (товар %s + доставка %s)",
			label, p.Name, o.Qty, stockBefore, it.Qty, FormatRub(cashBefore), FormatRub(s.Cash), FormatRub(cost), FormatRub(o.Fee)),
		map[string]any{"product_id": o.ProductID, "qty": o.Qty, "stock_before": stockBefore, "stock_after": it.Qty,
			"cash_before": cashBefore, "cash_after": s.Cash})
}
