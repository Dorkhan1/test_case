package game

import "fmt"

// Автоматизация: правила вида «если товара мало — заказать».
//
// Правило смотрит на «позицию» = на полке + уже в пути: иначе, пока машина едет,
// оно заказывало бы тот же товар каждый час.
//
// Условие (trigger_mode):
//   fixed    — позиция ≤ threshold;
//   forecast — позиция ≤ прогноз × (время доставки + страховой запас), в днях.
// Объём (order_mode):
//   fixed    — заказать qty;
//   upto     — дозаказать до уровня qty;
//   forecast — дозаказать до прогноз × (время доставки + дни запаса).
// При нехватке денег (on_insufficient):
//   skip     — не заказывать, записать отказ;
//   partial  — заказать сколько хватает денег, если товара выходит хотя бы
//              на MinOrderFeeRatio стоимостей доставки (иначе — как skip).
// Деньги для правил = касса − заказы в пути − резерв на аренду и зарплату одного дня.
//
// Срабатывание — операция «заказ оформлен» с source=rule и rule_id; в meta сохраняется,
// что видело правило (остаток, в пути, порог, прогноз, расчёт объёма). Через время
// доставки приходит операция «поставка» с тем же rule_id.

// runRules проверяет правила для перечисленных товаров магазина.
func (t *txn) runRules(storeID int64, products []string) error {
	for _, r := range t.st.Rules {
		if !r.Enabled {
			continue
		}
		if r.StoreID != nil && *r.StoreID != storeID {
			continue
		}
		for _, pid := range products {
			if r.ProductID != nil && *r.ProductID != pid {
				continue
			}
			if err := t.applyRule(r, storeID, pid); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *txn) runRulesAll() error {
	for _, s := range t.st.Stores {
		pids := make([]string, 0, len(s.Stock))
		for _, p := range Catalog {
			if s.Stock[p.ID] != nil {
				pids = append(pids, p.ID)
			}
		}
		if err := t.runRules(s.ID, pids); err != nil {
			return err
		}
	}
	return nil
}

// RuleDecision — что правило посчитало (для объяснения игроку).
type RuleDecision struct {
	Fire      bool
	OnHand    int64
	InTransit int64
	Position  int64
	Threshold int64
	Target    int64
	Qty       int64
	Forecast  float64
}

func (st *State) decide(r *Rule, storeID int64, pid string) RuleDecision {
	s := st.store(storeID)
	it := s.Stock[pid]
	cfg := st.AdaptCfg
	stage := StageByLevel(st.Game.Stage)
	fc := st.orderForecast(storeID, pid)
	lead := float64(stage.LeadHours) / hoursPerDay
	d := RuleDecision{Forecast: fc, OnHand: it.Qty, InTransit: st.InTransit(storeID, pid)}
	d.Position = d.OnHand + d.InTransit
	switch r.TriggerMode {
	case "forecast":
		d.Threshold = ceil(fc * (lead + cfg.SafetyDays))
	default:
		d.Threshold = r.Threshold
	}
	if d.Position > d.Threshold {
		return d
	}
	switch r.OrderMode {
	case "upto":
		d.Target = r.Qty
		d.Qty = r.Qty - d.Position
	case "forecast":
		d.Target = ceil(fc * (lead + cfg.CoverDays))
		if d.Target <= d.Threshold {
			d.Target = d.Threshold + 1
		}
		d.Qty = d.Target - d.Position
	default:
		d.Qty = r.Qty
	}
	if free := stage.Capacity - d.Position; d.Qty > free {
		d.Qty = free
	}
	d.Fire = d.Qty > 0
	return d
}

func (t *txn) applyRule(r *Rule, storeID int64, pid string) error {
	s := t.st.store(storeID)
	if s.Stock[pid] == nil {
		return nil
	}
	d := t.st.decide(r, storeID, pid)
	if !d.Fire {
		return nil
	}
	p, _ := ProductByID(pid)
	stage := StageByLevel(t.st.Game.Stage)
	qty := d.Qty
	meta := map[string]any{
		"rule":        DescribeRule(r),
		"stock":       d.OnHand,
		"in_transit":  d.InTransit,
		"threshold":   d.Threshold,
		"target":      d.Target,
		"forecast":    round1(d.Forecast),
		"requested":   d.Qty,
		"cash_before": s.Cash,
	}
	// Правила не трогают резерв на обязательные расходы дня (аренда + зарплата):
	// иначе автозаказ тратит всю выручку на товар, вечером касса уходит в минус,
	// заказы блокируются, полки пустеют — и магазин сам из этого не выходит.
	keepFree := stage.Rent + stage.Salary
	reserved := t.st.Reserved(storeID)
	available := s.Cash - reserved - keepFree
	meta["reserve"] = keepFree
	meta["reserved_orders"] = reserved
	if total := qty*p.BuyPrice + stage.DeliveryFee; total > available {
		affordable := int64(0)
		if available > stage.DeliveryFee {
			affordable = (available - stage.DeliveryFee) / p.BuyPrice
		}
		if r.OnInsufficient == "partial" && affordable > 0 && affordable*p.BuyPrice >= MinOrderFeeRatio*stage.DeliveryFee {
			qty = affordable
			meta["partial"] = true
		} else {
			// Не хватает денег: не меняем ни запас, ни деньги, но фиксируем отказ —
			// один раз в час для пары правило+товар+магазин, чтобы не засорять журнал.
			key := fmt.Sprintf("%d/%d/%s", r.ID, storeID, pid)
			now := t.st.Game.Day*100 + t.st.Game.Hour
			if t.st.failedAt[key] == now {
				return nil
			}
			t.st.failedAt[key] = now
			r.Failed++
			t.failedN++
			cost := d.Qty * p.BuyPrice
			opID, err := t.post(&Op{
				StoreID: storeID, Type: OpOrderReject, Source: SrcRule, RuleID: &r.ID, Amount: total, Meta: meta,
				Note: fmt.Sprintf("Правило #%d не смогло заказать %s × %d: нужно %s с доставкой, в кассе %s, из них %s в резерве заказов и %s — на аренду и зарплату",
					r.ID, p.Name, d.Qty, FormatRub(total), FormatRub(s.Cash), FormatRub(reserved), FormatRub(keepFree)),
				Lines: []Line{{ProductID: pid, Qty: d.Qty, UnitPrice: p.BuyPrice, UnitCost: p.BuyPrice, Amount: cost, Reason: "не хватает денег"}},
			})
			if err != nil {
				return err
			}
			return t.event("rule_failed", &storeID, &opID, &r.ID,
				fmt.Sprintf("Правило #%d: не хватает денег на %s × %d (%s с доставкой; свободно %s) — заказ не оформлен",
					r.ID, p.Name, d.Qty, FormatRub(total), FormatRub(max(available, 0))), meta)
		}
	}
	o, opID, err := t.placeOrder(storeID, pid, qty, SrcRule, &r.ID, meta, keepFree)
	if err != nil {
		return err
	}
	r.Fired++
	t.firedN++
	txt := fmt.Sprintf("Правило #%d заказало %s × %d: на полке %d, в пути %d, порог %d → приедет к %s, оплата %s при приёмке",
		r.ID, p.Name, qty, d.OnHand, d.InTransit, d.Threshold, fmtTime(o.ArriveDay, o.ArriveHour), FormatRub(o.Total()))
	if meta["partial"] == true {
		txt += fmt.Sprintf(" (хотели %d, денег хватило на %d)", d.Qty, qty)
	}
	return t.event("rule_fired", &storeID, &opID, &r.ID, txt,
		map[string]any{"product_id": pid, "qty": qty, "order_id": o.ID, "stock": d.OnHand, "in_transit": d.InTransit})
}

// orderForecast — сколько штук в день ожидаем ПРОДАТЬ при текущей цене:
// желаемый спрос (выученный прогноз) × доля тех, кого устраивает цена.
func (st *State) orderForecast(storeID int64, pid string) float64 {
	a := st.Adapt[AdaptKey{storeID, pid}]
	s := st.store(storeID)
	if a == nil || s == nil || s.Stock[pid] == nil {
		return 0
	}
	p, _ := ProductByID(pid)
	return a.Forecast * a.conversion(p, s.Stock[pid].Price)
}
