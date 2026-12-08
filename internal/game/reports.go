package game

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// ---------- Отчёт о результате за период ----------

// PnL — результат за период и движение денег.
//
// Результат = Выручка − Себестоимость проданного − Операционные расходы (аренда, зарплата, доставка).
// Закупка в результат не входит в момент оплаты: товар — это запас. В расход он
// попадает в момент продажи, по средневзвешенной закупочной цене (себестоимость).
// Инвестиции (переезд, открытие филиала), деньги владельца (изъятия и вложения)
// и переводы между точками в результат не входят — они показаны в движении денег.
type PnL struct {
	DayFrom      int   `json:"day_from"`
	DayTo        int   `json:"day_to"`
	Revenue      int64 `json:"revenue"`
	COGS         int64 `json:"cogs"`
	GrossProfit  int64 `json:"gross_profit"`
	Rent         int64 `json:"rent"`
	Salary       int64 `json:"salary"`
	DeliveryFees int64 `json:"delivery_fees"`
	OpEx         int64 `json:"opex"`
	Result       int64 `json:"result"`
	Purchases    int64 `json:"purchases"`
	Investments  int64 `json:"investments"`
	Withdrawals  int64 `json:"withdrawals"`
	Deposits     int64 `json:"deposits"`
	TransfersIn  int64 `json:"transfers_in"`
	TransfersOut int64 `json:"transfers_out"`
	CashStart    int64 `json:"cash_start"`
	CashEnd      int64 `json:"cash_end"`
	CashFlow     int64 `json:"cash_flow"`
	SalesCount   int64 `json:"sales_count"`
	LostCount    int64 `json:"lost_count"`
	LostAmount   int64 `json:"lost_amount"`
	OpsCount     int64 `json:"ops_count"`
}

func (e *Engine) Report(storeID *int64, from, to int) (*PnL, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.report(storeID, from, to)
}

func (e *Engine) report(storeID *int64, from, to int) (*PnL, error) {
	if from < 1 {
		from = 1
	}
	if to < from {
		to = from - 1 // пустой период
	}
	p := &PnL{DayFrom: from, DayTo: to}
	where := "day BETWEEN ? AND ?"
	args := []any{from, to}
	if storeID != nil {
		where += " AND store_id = ?"
		args = append(args, *storeID)
	}
	err := e.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN type='sale' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='sale' THEN cogs END),0),
		COALESCE(SUM(CASE WHEN type='expense' AND json_extract(meta,'$.kind')='rent' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='expense' AND json_extract(meta,'$.kind')='salary' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='expense' AND json_extract(meta,'$.kind')='delivery_fee' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='expense' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='delivery' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='investment' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='withdrawal' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='deposit' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='transfer_in' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='transfer_out' THEN amount END),0),
		COALESCE(SUM(cash_delta),0),
		COUNT(CASE WHEN type='sale' THEN 1 END),
		COUNT(CASE WHEN type='lost_sale' THEN 1 END),
		COALESCE(SUM(CASE WHEN type='lost_sale' THEN amount END),0),
		COUNT(*)
		FROM operations WHERE `+where, args...).Scan(
		&p.Revenue, &p.COGS, &p.Rent, &p.Salary, &p.DeliveryFees, &p.OpEx, &p.Purchases, &p.Investments, &p.Withdrawals, &p.Deposits,
		&p.TransfersIn, &p.TransfersOut, &p.CashFlow, &p.SalesCount, &p.LostCount, &p.LostAmount, &p.OpsCount)
	if err != nil {
		return nil, err
	}
	p.GrossProfit = p.Revenue - p.COGS
	p.Result = p.GrossProfit - p.OpEx

	// Касса на конец = начальные деньги + все движения до конца периода включительно.
	swhere, sargs := "", []any{}
	if storeID != nil {
		swhere, sargs = " WHERE id = ?", []any{*storeID}
	}
	var initial int64
	if err := e.db.QueryRow(`SELECT COALESCE(SUM(initial_cash),0) FROM stores`+swhere, sargs...).Scan(&initial); err != nil {
		return nil, err
	}
	ewhere := "day <= ?"
	eargs := []any{to}
	if storeID != nil {
		ewhere += " AND store_id = ?"
		eargs = append(eargs, *storeID)
	}
	var upTo int64
	if err := e.db.QueryRow(`SELECT COALESCE(SUM(cash_delta),0) FROM operations WHERE `+ewhere, eargs...).Scan(&upTo); err != nil {
		return nil, err
	}
	p.CashEnd = initial + upTo
	p.CashStart = p.CashEnd - p.CashFlow
	return p, nil
}

// ---------- Сверка ----------

type Check struct {
	Name     string `json:"name"`
	Explain  string `json:"explain"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	OK       bool   `json:"ok"`
}

// Reconcile пересчитывает всё из журнала операций и сравнивает с текущим состоянием.
func (e *Engine) Reconcile() ([]Check, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Check
	add := func(name, explain string, exp, act int64, money bool) {
		f := func(v int64) string {
			if money {
				return FormatRub(v)
			}
			return strconv.FormatInt(v, 10)
		}
		out = append(out, Check{Name: name, Explain: explain, Expected: f(exp), Actual: f(act), OK: exp == act})
	}
	for _, s := range e.st.Stores {
		var sum, dbCash int64
		if err := e.db.QueryRow(`SELECT COALESCE(SUM(cash_delta),0) FROM operations WHERE store_id=?`, s.ID).Scan(&sum); err != nil {
			return nil, err
		}
		if err := e.db.QueryRow(`SELECT cash FROM stores WHERE id=?`, s.ID).Scan(&dbCash); err != nil {
			return nil, err
		}
		add("Касса «"+s.Name+"»", "начальные деньги + сумма движений по всем операциям = деньги в кассе", s.InitialCash+sum, dbCash, true)

		var totalStock, lineSum int64
		if err := e.db.QueryRow(`SELECT COALESCE(SUM(qty),0) FROM stock WHERE store_id=?`, s.ID).Scan(&totalStock); err != nil {
			return nil, err
		}
		if err := e.db.QueryRow(`SELECT COALESCE(SUM(l.qty_delta),0) FROM op_lines l JOIN operations o ON o.id=l.op_id WHERE o.store_id=?`, s.ID).Scan(&lineSum); err != nil {
			return nil, err
		}
		add("Остатки «"+s.Name+"» (шт, все товары)", "сумма приходов − расходов по строкам операций = остаток на полках", lineSum, totalStock, false)
	}

	var mismatched int64
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM stock s LEFT JOIN (
		SELECT o.store_id, l.product_id, SUM(l.qty_delta) d FROM op_lines l JOIN operations o ON o.id=l.op_id GROUP BY 1,2
	) x ON x.store_id=s.store_id AND x.product_id=s.product_id WHERE s.qty != COALESCE(x.d,0)`).Scan(&mismatched); err != nil {
		return nil, err
	}
	add("Остатки по каждому товару", "число пар «магазин+товар», где остаток не равен сумме движений", 0, mismatched, false)

	var breaks int64
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM (
		SELECT cash_before, LAG(cash_after) OVER (PARTITION BY store_id ORDER BY id) prev FROM operations
	) WHERE prev IS NOT NULL AND prev != cash_before`).Scan(&breaks); err != nil {
		return nil, err
	}
	add("Непрерывность денег", "«деньги до» каждой операции = «деньги после» предыдущей; число разрывов", 0, breaks, false)

	var sbreaks int64
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM (
		SELECT l.stock_before, LAG(l.stock_after) OVER (PARTITION BY o.store_id, l.product_id ORDER BY l.op_id, l.rowid) prev
		FROM op_lines l JOIN operations o ON o.id=l.op_id
	) WHERE prev IS NOT NULL AND prev != stock_before`).Scan(&sbreaks); err != nil {
		return nil, err
	}
	add("Непрерывность остатков", "«остаток до» каждой строки = «остаток после» предыдущей по тому же товару; число разрывов", 0, sbreaks, false)

	var badSales int64
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM operations o WHERE o.type IN ('sale','delivery') AND (
		o.amount != (SELECT COALESCE(SUM(amount),0) FROM op_lines WHERE op_id=o.id)
		OR ABS(o.cash_delta) != o.amount)`).Scan(&badSales); err != nil {
		return nil, err
	}
	add("Суммы продаж и поставок", "сумма операции = сумме её строк = изменению денег; число несовпадений", 0, badSales, false)

	var ownerSum, ownerDB int64
	if err := e.db.QueryRow(`SELECT COALESCE(SUM(owner_delta),0) FROM operations`).Scan(&ownerSum); err != nil {
		return nil, err
	}
	if err := e.db.QueryRow(`SELECT owner_cash FROM game WHERE id=1`).Scan(&ownerDB); err != nil {
		return nil, err
	}
	add("Кошелёк владельца", "забрано − вложено обратно = личные деньги владельца (отдельно от касс)", ownerSum, ownerDB, true)

	pnl, err := e.report(nil, 1, e.st.Game.Day)
	if err != nil {
		return nil, err
	}
	var totalCash int64
	for _, s := range e.st.Stores {
		totalCash += s.Cash
	}
	add("Итог за всё время → деньги", "касса на начало + результат + (закупки − себестоимость, т.е. рост запаса со знаком −) − инвестиции − изъятия + вложения = все кассы",
		pnl.CashStart+pnl.Result-(pnl.Purchases-pnl.COGS)-pnl.Investments-pnl.Withdrawals+pnl.Deposits+pnl.TransfersIn-pnl.TransfersOut, totalCash, true)

	var delivered, deliveries int64
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM orders WHERE status='delivered'`).Scan(&delivered); err != nil {
		return nil, err
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM operations WHERE type='delivery'`).Scan(&deliveries); err != nil {
		return nil, err
	}
	add("Поставки = принятые заказы", "каждая поставка в журнале — это приехавший заказ, и наоборот", delivered, deliveries, false)

	var negStock int64
	e.db.QueryRow(`SELECT COUNT(*) FROM op_lines WHERE stock_after < 0`).Scan(&negStock)
	add("Отрицательных остатков", "продать товар, которого нет, нельзя ни разу", 0, negStock, false)
	return out, nil
}

// ---------- Журнал операций ----------

type OpFilter struct {
	StoreID   *int64
	Types     []string
	Source    string
	ProductID string
	RuleID    *int64
	DayFrom   int
	DayTo     int
	Query     string
	Limit     int
	Offset    int
}

type OpLineView struct {
	ProductID   string `json:"product_id"`
	Qty         int64  `json:"qty"`
	QtyDelta    int64  `json:"qty_delta"`
	UnitPrice   int64  `json:"unit_price"`
	UnitCost    int64  `json:"unit_cost"`
	Amount      int64  `json:"amount"`
	StockBefore int64  `json:"stock_before"`
	StockAfter  int64  `json:"stock_after"`
	Reason      string `json:"reason,omitempty"`
}

type OpView struct {
	ID         int64           `json:"id"`
	StoreID    int64           `json:"store_id"`
	Day        int             `json:"day"`
	Hour       int             `json:"hour"`
	Type       string          `json:"type"`
	Source     string          `json:"source"`
	RuleID     *int64          `json:"rule_id"`
	CashBefore int64           `json:"cash_before"`
	CashDelta  int64           `json:"cash_delta"`
	CashAfter  int64           `json:"cash_after"`
	Amount     int64           `json:"amount"`
	COGS       int64           `json:"cogs"`
	OwnerDelta int64           `json:"owner_delta"`
	Note       string          `json:"note"`
	Meta       json.RawMessage `json:"meta"`
	Lines      []OpLineView    `json:"lines"`
}

type OpTotals struct {
	Count     int64            `json:"count"`
	CashDelta int64            `json:"cash_delta"`
	ByType    map[string]int64 `json:"by_type"`       // сумма amount по типам
	CountType map[string]int64 `json:"count_by_type"` // количество по типам
	QtyIn     int64            `json:"qty_in"`
	QtyOut    int64            `json:"qty_out"`
}

type OpPage struct {
	Items  []OpView `json:"items"`
	Totals OpTotals `json:"totals"`
}

func (f *OpFilter) where() (string, []any) {
	var conds []string
	var args []any
	if f.StoreID != nil {
		conds = append(conds, "o.store_id = ?")
		args = append(args, *f.StoreID)
	}
	if len(f.Types) > 0 {
		ph := strings.TrimRight(strings.Repeat("?,", len(f.Types)), ",")
		conds = append(conds, "o.type IN ("+ph+")")
		for _, t := range f.Types {
			args = append(args, t)
		}
	}
	if f.Source != "" {
		conds = append(conds, "o.source = ?")
		args = append(args, f.Source)
	}
	if f.RuleID != nil {
		conds = append(conds, "o.rule_id = ?")
		args = append(args, *f.RuleID)
	}
	if f.DayFrom > 0 {
		conds = append(conds, "o.day >= ?")
		args = append(args, f.DayFrom)
	}
	if f.DayTo > 0 {
		conds = append(conds, "o.day <= ?")
		args = append(args, f.DayTo)
	}
	if f.ProductID != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM op_lines l WHERE l.op_id = o.id AND l.product_id = ?)")
		args = append(args, f.ProductID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		if id, err := strconv.ParseInt(strings.TrimPrefix(q, "#"), 10, 64); err == nil {
			conds = append(conds, "o.id = ?")
			args = append(args, id)
		} else {
			// поиск по описанию и по названию товара
			lq := strings.ToLower(q)
			var pids []any
			for _, p := range Catalog {
				if strings.Contains(strings.ToLower(p.Name), lq) {
					pids = append(pids, p.ID)
				}
			}
			c := "o.note LIKE ?"
			args = append(args, "%"+q+"%")
			if len(pids) > 0 {
				c += " OR EXISTS (SELECT 1 FROM op_lines l WHERE l.op_id = o.id AND l.product_id IN (" + strings.TrimRight(strings.Repeat("?,", len(pids)), ",") + "))"
				args = append(args, pids...)
			}
			conds = append(conds, "("+c+")")
		}
	}
	if len(conds) == 0 {
		return "1=1", args
	}
	return strings.Join(conds, " AND "), args
}

func (e *Engine) Operations(f OpFilter) (*OpPage, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	where, args := f.where()
	page := &OpPage{Items: []OpView{}, Totals: OpTotals{ByType: map[string]int64{}, CountType: map[string]int64{}}}

	rows, err := e.db.Query(`SELECT o.type, COUNT(*), COALESCE(SUM(o.amount),0), COALESCE(SUM(o.cash_delta),0) FROM operations o WHERE `+where+` GROUP BY o.type`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t string
		var c, a, d int64
		if err := rows.Scan(&t, &c, &a, &d); err != nil {
			rows.Close()
			return nil, err
		}
		page.Totals.Count += c
		page.Totals.CashDelta += d
		page.Totals.ByType[t] = a
		page.Totals.CountType[t] = c
	}
	rows.Close()

	lineWhere := ""
	largs := append([]any{}, args...)
	if f.ProductID != "" {
		lineWhere = " AND l.product_id = ?"
		largs = append(largs, f.ProductID)
	}
	if err := e.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN l.qty_delta>0 THEN l.qty_delta END),0), COALESCE(SUM(CASE WHEN l.qty_delta<0 THEN -l.qty_delta END),0)
		FROM operations o JOIN op_lines l ON l.op_id=o.id WHERE `+where+lineWhere, largs...).Scan(&page.Totals.QtyIn, &page.Totals.QtyOut); err != nil {
		return nil, err
	}

	qargs := append(append([]any{}, args...), f.Limit, f.Offset)
	rows, err = e.db.Query(`SELECT o.id, o.store_id, o.day, o.hour, o.type, o.source, o.rule_id, o.cash_before, o.cash_delta, o.cash_after,
		o.amount, o.cogs, o.owner_delta, o.note, o.meta FROM operations o WHERE `+where+` ORDER BY o.id DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, err
	}
	idx := map[int64]int{}
	var ids []any
	for rows.Next() {
		var v OpView
		var rid sql.NullInt64
		var meta string
		if err := rows.Scan(&v.ID, &v.StoreID, &v.Day, &v.Hour, &v.Type, &v.Source, &rid, &v.CashBefore, &v.CashDelta, &v.CashAfter,
			&v.Amount, &v.COGS, &v.OwnerDelta, &v.Note, &meta); err != nil {
			rows.Close()
			return nil, err
		}
		if rid.Valid {
			v.RuleID = &rid.Int64
		}
		v.Meta = json.RawMessage(meta)
		v.Lines = []OpLineView{}
		idx[v.ID] = len(page.Items)
		ids = append(ids, v.ID)
		page.Items = append(page.Items, v)
	}
	rows.Close()
	if len(ids) > 0 {
		rows, err = e.db.Query(`SELECT op_id, product_id, qty, qty_delta, unit_price, unit_cost, amount, stock_before, stock_after, reason
			FROM op_lines WHERE op_id IN (`+strings.TrimRight(strings.Repeat("?,", len(ids)), ",")+`) ORDER BY op_id, rowid`, ids...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var opID int64
			var l OpLineView
			if err := rows.Scan(&opID, &l.ProductID, &l.Qty, &l.QtyDelta, &l.UnitPrice, &l.UnitCost, &l.Amount, &l.StockBefore, &l.StockAfter, &l.Reason); err != nil {
				rows.Close()
				return nil, err
			}
			i := idx[opID]
			page.Items[i].Lines = append(page.Items[i].Lines, l)
		}
		rows.Close()
	}
	return page, nil
}

// ---------- Лента событий ----------

type EventView struct {
	ID      int64           `json:"id"`
	Day     int             `json:"day"`
	Hour    int             `json:"hour"`
	Kind    string          `json:"kind"`
	StoreID *int64          `json:"store_id"`
	OpID    *int64          `json:"op_id"`
	RuleID  *int64          `json:"rule_id"`
	Text    string          `json:"text"`
	Meta    json.RawMessage `json:"meta"`
}

func (e *Engine) Events(afterID int64, kinds []string, limit int) ([]EventView, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	where := "id > ?"
	args := []any{afterID}
	if len(kinds) > 0 {
		where += " AND kind IN (" + strings.TrimRight(strings.Repeat("?,", len(kinds)), ",") + ")"
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	args = append(args, limit)
	rows, err := e.db.Query(`SELECT id, day, hour, kind, store_id, op_id, rule_id, text, meta FROM events WHERE `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EventView{}
	for rows.Next() {
		var v EventView
		var sid, oid, rid sql.NullInt64
		var meta string
		if err := rows.Scan(&v.ID, &v.Day, &v.Hour, &v.Kind, &sid, &oid, &rid, &v.Text, &meta); err != nil {
			return nil, err
		}
		if sid.Valid {
			v.StoreID = &sid.Int64
		}
		if oid.Valid {
			v.OpID = &oid.Int64
		}
		if rid.Valid {
			v.RuleID = &rid.Int64
		}
		v.Meta = json.RawMessage(meta)
		out = append(out, v)
	}
	return out, nil
}

// ---------- Статистика по дням ----------

type DayStat struct {
	Day       int   `json:"day"`
	Revenue   int64 `json:"revenue"`
	COGS      int64 `json:"cogs"`
	OpEx      int64 `json:"opex"`
	Result    int64 `json:"result"`
	Checks    int64 `json:"checks"` // число чеков (продаж)
	LostQty   int64 `json:"lost_qty"`
	Withdrawn int64 `json:"withdrawn"`
	CashEnd   int64 `json:"cash_end"`
}

func (e *Engine) DailyStats(storeID *int64) ([]DayStat, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	where, args := "1=1", []any{}
	if storeID != nil {
		where, args = "store_id = ?", []any{*storeID}
	}
	rows, err := e.db.Query(`SELECT day,
		COALESCE(SUM(CASE WHEN type='sale' THEN amount END),0),
		COALESCE(SUM(CASE WHEN type='sale' THEN cogs END),0),
		COALESCE(SUM(CASE WHEN type='expense' THEN amount END),0),
		COUNT(CASE WHEN type='sale' THEN 1 END),
		COALESCE(SUM(CASE WHEN type='withdrawal' THEN amount END),0),
		COALESCE(SUM(cash_delta),0)
		FROM operations WHERE `+where+` GROUP BY day ORDER BY day`, args...)
	if err != nil {
		return nil, err
	}
	var out []DayStat
	for rows.Next() {
		var d DayStat
		var delta int64
		if err := rows.Scan(&d.Day, &d.Revenue, &d.COGS, &d.OpEx, &d.Checks, &d.Withdrawn, &delta); err != nil {
			rows.Close()
			return nil, err
		}
		d.Result = d.Revenue - d.COGS - d.OpEx
		d.CashEnd = delta // накопим ниже
		out = append(out, d)
	}
	rows.Close()
	// lost qty по дням
	lrows, err := e.db.Query(`SELECT o.day, COALESCE(SUM(l.qty),0) FROM operations o JOIN op_lines l ON l.op_id=o.id
		WHERE o.type='lost_sale' AND l.reason='нет в наличии' AND `+strings.ReplaceAll(where, "store_id", "o.store_id")+` GROUP BY o.day`, args...)
	if err != nil {
		return nil, err
	}
	lost := map[int]int64{}
	for lrows.Next() {
		var d int
		var q int64
		lrows.Scan(&d, &q)
		lost[d] = q
	}
	lrows.Close()
	var initial int64
	if storeID != nil {
		e.db.QueryRow(`SELECT initial_cash FROM stores WHERE id=?`, *storeID).Scan(&initial)
	} else {
		e.db.QueryRow(`SELECT COALESCE(SUM(initial_cash),0) FROM stores`).Scan(&initial)
	}
	run := initial
	for i := range out {
		run += out[i].CashEnd
		out[i].CashEnd = run
		out[i].LostQty = lost[out[i].Day]
	}
	if out == nil {
		out = []DayStat{}
	}
	return out, nil
}

// ---------- Адаптация: история ----------

type AdaptLogRow struct {
	Day       int     `json:"day"`
	Kind      string  `json:"kind"`
	Sold      float64 `json:"sold"`
	Lost      float64 `json:"lost"`
	LostPrice float64 `json:"lost_price"`
	Observed  float64 `json:"observed"`
	Old       float64 `json:"old"`
	New       float64 `json:"new"`
}

func (e *Engine) AdaptationHistory(storeID int64, productID string) ([]AdaptLogRow, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rows, err := e.db.Query(`SELECT day, kind, sold, lost, lost_price, observed, old_value, new_value FROM adaptation_log
		WHERE store_id=? AND product_id=? ORDER BY id`, storeID, productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdaptLogRow{}
	for rows.Next() {
		var r AdaptLogRow
		if err := rows.Scan(&r.Day, &r.Kind, &r.Sold, &r.Lost, &r.LostPrice, &r.Observed, &r.Old, &r.New); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// ---------- Снимок состояния для клиента ----------

type ItemView struct {
	ProductID string  `json:"product_id"`
	Qty       int64   `json:"qty"`
	Price     int64   `json:"price"`
	AvgCost   int64   `json:"avg_cost"`
	Forecast  float64 `json:"forecast"` // желаемый спрос, шт/день
	Initial   float64 `json:"initial_forecast"`
	Conv      float64 `json:"conversion"`     // доля, согласная на текущую цену
	ConvN     int64   `json:"conversion_n"`   // на скольких штуках желаемого спроса при этой цене
	OrderFc   float64 `json:"order_forecast"` // ожидаемые продажи при текущей цене = forecast × conversion
	Samples   int     `json:"samples"`
	LastObs   float64 `json:"last_observed"`
	InTransit int64   `json:"in_transit"`
	SoldToday int64   `json:"sold_today"`
	LostToday int64   `json:"lost_today"`
}

type StoreView struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Location     string     `json:"location"`
	LocationName string     `json:"location_name"`
	Cash         int64      `json:"cash"`
	InitialCash  int64      `json:"initial_cash"`
	OpenedDay    int        `json:"opened_day"`
	Items        []ItemView `json:"items"`
	RevenueToday int64      `json:"revenue_today"`
	Reserved     int64      `json:"reserved"` // зарезервировано под заказы в пути
}

type RuleView struct {
	Rule
	Description string `json:"description"`
}

type StateView struct {
	Game         GameRow         `json:"game"`
	Stage        Stage           `json:"stage"`
	NextStage    *Stage          `json:"next_stage"`
	Stages       []Stage         `json:"stages"`
	Requirements []Requirement   `json:"requirements"`
	Stores       []StoreView     `json:"stores"`
	Rules        []RuleView      `json:"rules"`
	AdaptConfig  AdaptConfig     `json:"adapt_config"`
	Products     []Product       `json:"products"`
	Locations    []Location      `json:"locations"`
	TotalCash    int64           `json:"total_cash"`
	Result7      int64           `json:"result_7"`
	RevenueToday int64           `json:"revenue_today"`
	OpsCount     int64           `json:"ops_count"`
	Orders       []*PendingOrder `json:"orders"` // заказы в пути
}

func (e *Engine) State() (*StateView, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.st
	v := &StateView{Game: st.Game, Stage: *StageByLevel(st.Game.Stage), Stages: Stages, AdaptConfig: st.AdaptCfg,
		Products: Catalog, Locations: Locations}
	if st.Game.Stage < len(Stages) {
		ns := *StageByLevel(st.Game.Stage + 1)
		v.NextStage = &ns
	}
	reqs, err := e.requirements()
	if err != nil {
		return nil, err
	}
	v.Requirements = reqs

	type key struct {
		s int64
		p string
	}
	sold, lost := map[key]int64{}, map[key]int64{}
	rev := map[int64]int64{}
	rows, err := e.db.Query(`SELECT o.store_id, l.product_id, o.type, l.reason, SUM(l.qty), SUM(l.amount) FROM operations o JOIN op_lines l ON l.op_id=o.id
		WHERE o.day=? AND o.type IN ('sale','lost_sale') GROUP BY 1,2,3,4`, st.Game.Day)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var typ, reason string
		var q, a int64
		if err := rows.Scan(&k.s, &k.p, &typ, &reason, &q, &a); err != nil {
			rows.Close()
			return nil, err
		}
		if typ == "sale" {
			sold[k] += q
			rev[k.s] += a
		} else if reason == "нет в наличии" {
			lost[k] += q
		}
	}
	rows.Close()

	for _, s := range sortedStores(st) {
		loc, _ := LocationByID(s.Location)
		sv := StoreView{ID: s.ID, Name: s.Name, Location: s.Location, LocationName: loc.Name, Cash: s.Cash, InitialCash: s.InitialCash,
			OpenedDay: s.OpenedDay, RevenueToday: rev[s.ID], Reserved: st.Reserved(s.ID)}
		for _, p := range Catalog {
			it := s.Stock[p.ID]
			if it == nil {
				continue
			}
			iv := ItemView{ProductID: p.ID, Qty: it.Qty, Price: it.Price, AvgCost: it.AvgCost, InTransit: st.InTransit(s.ID, p.ID),
				SoldToday: sold[key{s.ID, p.ID}], LostToday: lost[key{s.ID, p.ID}]}
			if a := st.Adapt[AdaptKey{s.ID, p.ID}]; a != nil {
				iv.Forecast, iv.Initial, iv.Samples, iv.LastObs = a.Forecast, a.Initial, a.Samples, a.LastObserved
				iv.Conv = round2(a.conversion(&p, it.Price))
				if a.ConvPrice == it.Price {
					iv.ConvN = a.ConvWanted
				}
				iv.OrderFc = round1(a.Forecast * iv.Conv)
			}
			sv.Items = append(sv.Items, iv)
		}
		v.TotalCash += s.Cash
		v.RevenueToday += sv.RevenueToday
		v.Stores = append(v.Stores, sv)
	}
	for _, r := range st.Rules {
		v.Rules = append(v.Rules, RuleView{Rule: *r, Description: DescribeRule(r)})
	}
	if v.Rules == nil {
		v.Rules = []RuleView{}
	}
	pnl, err := e.report(nil, st.Game.Day-7, st.Game.Day-1)
	if err != nil {
		return nil, err
	}
	v.Result7 = pnl.Result
	v.Orders = st.Orders
	if v.Orders == nil {
		v.Orders = []*PendingOrder{}
	}
	e.db.QueryRow(`SELECT COUNT(*) FROM operations`).Scan(&v.OpsCount)
	return v, nil
}

// RulePreview — что сделало бы правило прямо сейчас (для UI «как сработает»).
type RulePreview struct {
	StoreID   int64   `json:"store_id"`
	ProductID string  `json:"product_id"`
	Stock     int64   `json:"stock"`
	InTransit int64   `json:"in_transit"`
	Threshold int64   `json:"threshold"`
	Qty       int64   `json:"qty"`
	Forecast  float64 `json:"forecast"`
	Fire      bool    `json:"fire"`
}

func (e *Engine) PreviewRule(in RuleInput) ([]RulePreview, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.validateRule(&in); err != nil {
		return nil, err
	}
	r := &Rule{StoreID: in.StoreID, ProductID: in.ProductID, TriggerMode: in.TriggerMode, Threshold: in.Threshold, OrderMode: in.OrderMode, Qty: in.Qty}
	var out []RulePreview
	for _, s := range e.st.Stores {
		if r.StoreID != nil && *r.StoreID != s.ID {
			continue
		}
		for _, p := range Catalog {
			if s.Stock[p.ID] == nil || (r.ProductID != nil && *r.ProductID != p.ID) {
				continue
			}
			d := e.st.decide(r, s.ID, p.ID)
			out = append(out, RulePreview{StoreID: s.ID, ProductID: p.ID, Stock: s.Stock[p.ID].Qty, InTransit: d.InTransit, Threshold: d.Threshold, Qty: d.Qty, Forecast: d.Forecast, Fire: d.Fire})
		}
	}
	return out, nil
}

var _ = fmt.Sprint
