package game

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"
)

// Visit — один покупатель (или машина поставщика) для анимации на клиенте.
type Visit struct {
	Kind    string      `json:"kind"` // customer | delivery
	StoreID int64       `json:"store_id"`
	RuleID  int64       `json:"rule_id,omitempty"`
	Bought  []VisitLine `json:"bought"`
	Missed  []VisitLine `json:"missed"`
	Amount  int64       `json:"amount"`
	Avatar  int         `json:"avatar"`
}

type VisitLine struct {
	ProductID string `json:"product_id"`
	Qty       int64  `json:"qty"`
	Reason    string `json:"reason,omitempty"`
}

type AdvanceResult struct {
	Hours       int     `json:"hours"`
	Operations  int     `json:"operations"`
	RulesFired  int     `json:"rules_fired"`
	RulesFailed int     `json:"rules_failed"`
	DaysClosed  int     `json:"days_closed"`
	Visits      []Visit `json:"visits"`
	ElapsedMs   int64   `json:"elapsed_ms"`
}

const maxVisitsReturned = 300

// Advance проматывает игровое время на hours рабочих часов.
// Всё выполняется одной транзакцией: либо все операции записаны, либо ни одной.
func (e *Engine) Advance(hours int, withVisits bool) (*AdvanceResult, error) {
	if hours <= 0 || hours > CloseHour*400 {
		return nil, userErr(ErrBadRequest, "hours: от 1 до %d", CloseHour*400)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	start := time.Now()
	res := &AdvanceResult{Hours: hours}
	err := e.do(func(t *txn) error {
		t.keepVis = withVisits
		for i := 0; i < hours; i++ {
			closed, err := t.tickHour()
			if err != nil {
				return err
			}
			if closed {
				res.DaysClosed++
			}
		}
		res.Operations, res.RulesFired, res.RulesFailed = t.created, t.firedN, t.failedN
		res.Visits = t.visits
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res, nil
}

// Generate — большой поток операций: симуляция N игровых дней целиком.
func (e *Engine) Generate(days int) (*AdvanceResult, error) {
	if days <= 0 || days > 365 {
		return nil, userErr(ErrBadRequest, "дней: от 1 до 365")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	start := time.Now()
	res := &AdvanceResult{}
	err := e.do(func(t *txn) error {
		target := t.st.Game.Day + days
		for t.st.Game.Day < target {
			closed, err := t.tickHour()
			if err != nil {
				return err
			}
			res.Hours++
			if closed {
				res.DaysClosed++
			}
		}
		res.Operations, res.RulesFired, res.RulesFailed = t.created, t.firedN, t.failedN
		return t.event("generated", nil, nil, nil, fmt.Sprintf("Сгенерировано %d дн.: %d операций, правила сработали %d раз, отказов %d",
			days, t.created, t.firedN, t.failedN), map[string]any{"days": days, "ops": t.created})
	})
	if err != nil {
		return nil, err
	}
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res, nil
}

// tickHour — один рабочий час во всех магазинах. Возвращает true, если день закрылся.
func (t *txn) tickHour() (bool, error) {
	g := &t.st.Game
	for _, s := range t.st.Stores {
		if err := t.simulateStoreHour(s); err != nil {
			return false, err
		}
	}
	g.Hour++
	closed := false
	if g.Hour >= CloseHour {
		if err := t.closeDay(); err != nil {
			return false, err
		}
		g.Day++
		g.Hour = OpenHour
		closed = true
	}
	// машины, которые должны приехать к новому часу
	return closed, t.receiveDue()
}

// rng детерминирован: зависит только от seed игры, дня, часа и магазина.
// Одинаковый seed → одинаковый поток покупателей (удобно для проверки и тестов).
func (t *txn) rng(storeID int64) *rand.Rand {
	g := t.st.Game
	return rand.New(rand.NewPCG(uint64(g.Seed), uint64(g.Day)<<20|uint64(g.Hour)<<12|uint64(storeID)))
}

// TrueDemandWeight — скрытая «истинная» привлекательность товара в районе и в день.
func TrueDemandWeight(p *Product, loc *Location, day int) float64 {
	w := p.Popularity
	if p.Season > 0 {
		// 14-дневный «сезон»: мороженое и газировка то в моде, то нет
		w *= 1 + p.Season*math.Sin(2*math.Pi*float64(day)/14)
	}
	if loc != nil {
		if k, ok := loc.Prefs[p.Category]; ok {
			w *= k
		}
	}
	if w < 0.01 {
		w = 0.01
	}
	return w
}

// buyProbability — вероятность купить при данной цене (эластичность к цене).
func buyProbability(p *Product, price int64) float64 {
	if price <= p.BasePrice {
		return 1
	}
	return math.Pow(float64(p.BasePrice)/float64(price), p.Elasticity*2)
}

func (t *txn) simulateStoreHour(s *Store) error {
	g := t.st.Game
	stage := StageByLevel(g.Stage)
	loc, _ := LocationByID(s.Location)
	r := t.rng(s.ID)

	// В начале часа правила проверяют все товары: иначе товар с нулевым остатком,
	// который ни разу не продавался, никогда бы не дозаказывался.
	all := make([]string, 0, len(s.Stock))
	for _, p := range Catalog {
		if s.Stock[p.ID] != nil {
			all = append(all, p.ID)
		}
	}
	if err := t.runRules(s.ID, all); err != nil {
		return err
	}

	lambda := stage.Traffic * loc.Traffic * hourShare(g.Hour)
	n := poisson(r, lambda)

	// товары, которые покупатель может захотеть (доступные на этапе)
	type cand struct {
		p *Product
		w float64
	}
	var cands []cand
	total := 0.0
	for i := range Catalog {
		p := &Catalog[i]
		if s.Stock[p.ID] == nil {
			continue
		}
		w := TrueDemandWeight(p, loc, g.Day)
		cands = append(cands, cand{p, w})
		total += w
	}
	if len(cands) == 0 {
		return nil
	}
	pick := func(exclude map[string]bool) *Product {
		x := r.Float64() * total
		for _, c := range cands {
			if exclude[c.p.ID] {
				continue
			}
			x -= c.w
			if x <= 0 {
				return c.p
			}
		}
		for _, c := range cands {
			if !exclude[c.p.ID] {
				return c.p
			}
		}
		return nil
	}

	for i := 0; i < n; i++ {
		k := 1
		if x := r.Float64(); x > 0.9 {
			k = 3
		} else if x > 0.6 {
			k = 2
		}
		if k > len(cands) {
			k = len(cands)
		}
		want := map[string]bool{}
		var sold, missed []Line
		var amount, cogs int64
		visit := Visit{Kind: "customer", StoreID: s.ID}
		for j := 0; j < k; j++ {
			p := pick(want)
			if p == nil {
				break
			}
			want[p.ID] = true
			q := int64(1)
			if r.Float64() < 0.2 {
				q = 2
			}
			it := s.Stock[p.ID]
			accepted := r.Float64() <= buyProbability(p, it.Price)
			if a := t.st.Adapt[AdaptKey{s.ID, p.ID}]; a != nil && t.st.AdaptCfg.Enabled {
				a.observeWant(it.Price, q, accepted) // конверсия при текущей цене
			}
			if !accepted {
				missed = append(missed, Line{ProductID: p.ID, Qty: q, UnitPrice: it.Price, Amount: q * it.Price, Reason: "дорого"})
				continue
			}
			have := it.Qty
			got := q
			if have < q {
				got = have
			}
			if got > 0 {
				sold = append(sold, Line{ProductID: p.ID, Qty: got, QtyDelta: -got, UnitPrice: it.Price, UnitCost: it.AvgCost, Amount: got * it.Price})
				amount += got * it.Price
				cogs += got * it.AvgCost
			}
			if got < q {
				missed = append(missed, Line{ProductID: p.ID, Qty: q - got, UnitPrice: it.Price, Amount: (q - got) * it.Price, Reason: "нет в наличии"})
			}
		}
		cust := fmt.Sprintf("Покупатель №%d", t.st.Game.NextCust)
		visit.Avatar = int(t.st.Game.NextCust % 12)
		t.st.Game.NextCust++
		var touched []string
		if len(sold) > 0 {
			if _, err := t.post(&Op{StoreID: s.ID, Type: OpSale, Source: SrcCustomer, CashDelta: amount, Amount: amount, COGS: cogs,
				Note: cust, Lines: sold}); err != nil {
				return err
			}
			for _, l := range sold {
				touched = append(touched, l.ProductID)
				visit.Bought = append(visit.Bought, VisitLine{ProductID: l.ProductID, Qty: l.Qty})
			}
		}
		if len(missed) > 0 {
			var lost int64
			for _, l := range missed {
				lost += l.Amount
				visit.Missed = append(visit.Missed, VisitLine{ProductID: l.ProductID, Qty: l.Qty, Reason: l.Reason})
			}
			if _, err := t.post(&Op{StoreID: s.ID, Type: OpLostSale, Source: SrcCustomer, Amount: lost,
				Note: cust + ": не купил", Lines: missed}); err != nil {
				return err
			}
		}
		visit.Amount = amount
		if t.keepVis && len(t.visits) < maxVisitsReturned {
			t.visits = append(t.visits, visit)
		}
		if len(touched) > 0 {
			if err := t.runRules(s.ID, touched); err != nil {
				return err
			}
		}
	}
	return nil
}

// closeDay — конец рабочего дня: аренда и зарплата, затем обучение прогноза.
func (t *txn) closeDay() error {
	g := t.st.Game
	stage := StageByLevel(g.Stage)
	for _, s := range t.st.Stores {
		if stage.Rent > 0 {
			if _, err := t.post(&Op{StoreID: s.ID, Type: OpExpense, Source: SrcSystem, CashDelta: -stage.Rent, Amount: stage.Rent,
				Note: "Аренда за день", Meta: map[string]any{"kind": "rent"}, AllowNegativeCash: true}); err != nil {
				return err
			}
		}
		if stage.Salary > 0 {
			if _, err := t.post(&Op{StoreID: s.ID, Type: OpExpense, Source: SrcSystem, CashDelta: -stage.Salary, Amount: stage.Salary,
				Note: "Зарплата продавца", Meta: map[string]any{"kind": "salary"}, AllowNegativeCash: true}); err != nil {
				return err
			}
		}
		if s.Cash < 0 {
			if err := t.event("cash_gap", &s.ID, nil, nil,
				fmt.Sprintf("Кассовый разрыв в «%s»: %s. Заказы и изъятия заблокированы, пока касса не станет положительной. Можно вложить личные деньги.", s.Name, FormatRub(s.Cash)), nil); err != nil {
				return err
			}
		}
	}
	return t.learnDay()
}

func poisson(r *rand.Rand, lambda float64) int {
	if lambda <= 0 {
		return 0
	}
	if lambda > 60 {
		v := int(math.Round(lambda + math.Sqrt(lambda)*r.NormFloat64()))
		if v < 0 {
			return 0
		}
		return v
	}
	L := math.Exp(-lambda)
	k := 0
	p := 1.0
	for {
		p *= r.Float64()
		if p <= L {
			return k
		}
		k++
	}
}
