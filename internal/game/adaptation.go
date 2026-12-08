package game

import (
	"fmt"
	"math"
	"sort"
)

// Адаптация: прогноз дневного спроса по каждому товару в каждом магазине.
//
// Адаптация учит две величины.
//
// 1. Желаемый спрос (forecast): сколько штук в день покупатели ХОТЯТ купить.
//    Сигнал за закрытый день: observed = продано + «нет в наличии» + «дорого».
//    Симуляция записывает каждое желание покупателя, поэтому спрос наблюдаем
//    полностью, даже при пустой полке. Цена в эту величину не входит, и смена цены
//    не ломает выученное.
//    Правило изменения — экспоненциальное сглаживание:
//        forecast_new = alpha × observed + (1 − alpha) × forecast_old
//    Начальное значение — плановый прогноз из каталога (трафик этапа и района).
//
// 2. Конверсия при текущей цене: какая доля желаний превращается в покупку.
//    Считается по каждому покупателю (не раз в день) с априорной оценкой
//    (priorConversion, вес convPriorWeight), сбрасывается при смене цены.
//
// Прогноз для заказа = forecast × конверсия. Он задаёт порог и объём правил
// «по прогнозу». Проведённые операции не меняются: в каждой автопоставке в meta
// записан прогноз, с которым она была рассчитана.

func (t *txn) learnDay() error {
	cfg := t.st.AdaptCfg
	g := t.st.Game
	if !cfg.Enabled {
		return nil
	}
	type agg struct{ sold, lost, lostPrice float64 }
	obs := map[AdaptKey]*agg{}
	rows, err := t.tx.Query(`
		SELECT o.store_id, l.product_id,
		       SUM(CASE WHEN o.type = 'sale' THEN l.qty ELSE 0 END),
		       SUM(CASE WHEN o.type = 'lost_sale' AND l.reason = 'нет в наличии' THEN l.qty ELSE 0 END),
		       SUM(CASE WHEN o.type = 'lost_sale' AND l.reason = 'дорого' THEN l.qty ELSE 0 END)
		FROM operations o JOIN op_lines l ON l.op_id = o.id
		WHERE o.day = ? AND o.type IN ('sale', 'lost_sale')
		GROUP BY o.store_id, l.product_id`, g.Day)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k AdaptKey
		a := &agg{}
		if err := rows.Scan(&k.StoreID, &k.ProductID, &a.sold, &a.lost, &a.lostPrice); err != nil {
			rows.Close()
			return err
		}
		obs[k] = a
	}
	rows.Close()

	for _, s := range t.st.Stores {
		if s.OpenedDay == g.Day && s.ID != t.st.Stores[0].ID {
			continue // филиал открыт посреди дня — неполный день не учим
		}
		type change struct {
			pid           string
			old, new, obs float64
		}
		var changes []change
		for _, p := range Catalog {
			k := AdaptKey{s.ID, p.ID}
			a := t.st.Adapt[k]
			if a == nil {
				continue
			}
			o := obs[k]
			sold, lost, lostPrice := 0.0, 0.0, 0.0
			if o != nil {
				sold, lost, lostPrice = o.sold, o.lost, o.lostPrice
			}
			observed := sold + lost + lostPrice
			old := a.Forecast
			a.Forecast = round2(cfg.Alpha*observed + (1-cfg.Alpha)*old)
			a.Samples++
			a.LastObserved = observed
			a.dirty = true
			if _, err := t.tx.Exec(`INSERT INTO adaptation_log(day, store_id, product_id, kind, sold, lost, lost_price, observed, old_value, new_value) VALUES (?, ?, ?, 'update', ?, ?, ?, ?, ?, ?)`,
				g.Day, s.ID, p.ID, sold, lost, lostPrice, observed, old, a.Forecast); err != nil {
				return err
			}
			changes = append(changes, change{p.ID, old, a.Forecast, observed})
		}
		// в ленту — самое заметное изменение дня
		sort.Slice(changes, func(i, j int) bool {
			return math.Abs(changes[i].new-changes[i].old) > math.Abs(changes[j].new-changes[j].old)
		})
		if len(changes) > 0 && math.Abs(changes[0].new-changes[0].old) >= 1 {
			c := changes[0]
			p, _ := ProductByID(c.pid)
			sid := s.ID
			if err := t.event("adaptation", &sid, nil, nil,
				fmt.Sprintf("Адаптация (%s): спрос на «%s» %.1f → %.1f шт/день — за день хотели купить %.0f", s.Name, p.Name, c.old, c.new, c.obs),
				map[string]any{"product_id": c.pid, "old": c.old, "new": c.new, "observed": c.obs}); err != nil {
				return err
			}
		}
	}
	return nil
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

func (e *Engine) SetAdaptConfig(c AdaptConfig) error {
	if c.Alpha <= 0 || c.Alpha > 1 {
		return userErr(ErrBadRequest, "alpha должна быть в диапазоне (0; 1]")
	}
	if c.CoverDays < 0.5 || c.CoverDays > 7 {
		return userErr(ErrBadRequest, "запас на дней: от 0,5 до 7")
	}
	if c.SafetyDays < 0 || c.SafetyDays > c.CoverDays {
		return userErr(ErrBadRequest, "страховой запас: от 0 до «запаса на дней»")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.do(func(t *txn) error {
		if _, err := t.tx.Exec(`UPDATE adaptation_config SET alpha=?, cover_days=?, safety_days=?, enabled=? WHERE id=1`,
			c.Alpha, c.CoverDays, c.SafetyDays, c.Enabled); err != nil {
			return err
		}
		old := t.st.AdaptCfg
		t.st.AdaptCfg = c
		return t.event("adaptation_config", nil, nil, nil,
			fmt.Sprintf("Параметры адаптации: alpha %.2f → %.2f, запас %.1f → %.1f дн, страховой %.1f → %.1f дн, обучение %s",
				old.Alpha, c.Alpha, old.CoverDays, c.CoverDays, old.SafetyDays, c.SafetyDays, onOff(c.Enabled)), nil)
	})
}

func onOff(b bool) string {
	if b {
		return "вкл"
	}
	return "выкл"
}

// ResetAdaptation возвращает выученные прогнозы к плановым значениям.
// Журнал операций не трогается. withConfig — заодно вернуть параметры по умолчанию.
func (e *Engine) ResetAdaptation(withConfig bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.do(func(t *txn) error {
		g := t.st.Game
		n := 0
		for _, a := range t.st.Adapt {
			if _, err := t.tx.Exec(`INSERT INTO adaptation_log(day, store_id, product_id, kind, old_value, new_value) VALUES (?, ?, ?, 'reset', ?, ?)`,
				g.Day, a.StoreID, a.ProductID, a.Forecast, a.Initial); err != nil {
				return err
			}
			a.Forecast, a.Samples, a.LastObserved, a.dirty = a.Initial, 0, 0, true
			a.ConvWanted, a.ConvBought = 0, 0 // конверсия — снова по априорной оценке
			n++
		}
		txt := fmt.Sprintf("Адаптация сброшена: %d прогнозов возвращены к плановым значениям", n)
		if withConfig {
			c := DefaultAdaptConfig
			if _, err := t.tx.Exec(`UPDATE adaptation_config SET alpha=?, cover_days=?, safety_days=?, enabled=1 WHERE id=1`,
				c.Alpha, c.CoverDays, c.SafetyDays); err != nil {
				return err
			}
			t.st.AdaptCfg = c
			txt += ", параметры — по умолчанию"
		}
		return t.event("adaptation_reset", nil, nil, nil, txt, nil)
	})
}

// rescaleForStage вызывается при переезде на новый этап. У этапа другой поток
// покупателей, поэтому:
//   - план (initial) пересчитывается под новый этап — сброс адаптации вернёт к плану
//     этого этапа, а не ларька;
//   - выученный прогноз умножается на отношение трафика этапов: форма спроса
//     (какой товар популярнее) сохраняется, а масштаб сразу правильный, без
//     недели пустых полок, пока сглаживание догоняет.
//
// Каждое изменение пишется в adaptation_log с kind = 'rescale'.
func (t *txn) rescaleForStage(from, to int) error {
	ratio := StageByLevel(to).Traffic / StageByLevel(from).Traffic
	g := t.st.Game
	n := 0
	for _, s := range t.st.Stores {
		loc, _ := LocationByID(s.Location)
		for _, p := range Catalog {
			a := t.st.Adapt[AdaptKey{s.ID, p.ID}]
			if a == nil {
				continue
			}
			newInit := planForecast(&p, to, loc)
			newFc := round2(a.Forecast * ratio)
			if newInit == a.Initial && newFc == a.Forecast {
				continue
			}
			if _, err := t.tx.Exec(`INSERT INTO adaptation_log(day, store_id, product_id, kind, old_value, new_value) VALUES (?, ?, ?, 'rescale', ?, ?)`,
				g.Day, s.ID, p.ID, a.Forecast, newFc); err != nil {
				return err
			}
			a.Initial, a.Forecast, a.dirty = newInit, newFc, true
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return t.event("adaptation_rescale", nil, nil, nil,
		fmt.Sprintf("Адаптация: этап «%s» — покупателей в %.1f раза больше. %d прогнозов умножены на %.2f, план пересчитан под новый этап (выученная разница между товарами сохранена).",
			StageByLevel(to).Name, ratio, n, ratio), map[string]any{"ratio": ratio, "from": from, "to": to})
}
