package game

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Engine — вся игра. Текущее состояние (кассы, остатки, правила, параметры
// адаптации) держится в памяти и в SQLite одновременно: каждая команда
// выполняется в одной транзакции БД; если что-то пошло не так — транзакция
// откатывается, а состояние перечитывается из БД.
type Engine struct {
	mu  sync.Mutex
	db  *sql.DB
	st  *State
	now func() time.Time
}

type GameRow struct {
	Day       int   `json:"day"`
	Hour      int   `json:"hour"`
	Stage     int   `json:"stage"`
	Seed      int64 `json:"seed"`
	OwnerCash int64 `json:"owner_cash"`
	NextCust  int64 `json:"-"`
}

type StockItem struct {
	ProductID string `json:"product_id"`
	Qty       int64  `json:"qty"`
	Price     int64  `json:"price"`
	AvgCost   int64  `json:"avg_cost"`
	dirty     bool
}

type Store struct {
	ID          int64                 `json:"id"`
	Name        string                `json:"name"`
	Location    string                `json:"location"`
	Cash        int64                 `json:"cash"`
	InitialCash int64                 `json:"initial_cash"`
	OpenedDay   int                   `json:"opened_day"`
	Stock       map[string]*StockItem `json:"-"`
	dirty       bool
}

type Rule struct {
	ID             int64   `json:"id"`
	StoreID        *int64  `json:"store_id"`
	ProductID      *string `json:"product_id"`
	Enabled        bool    `json:"enabled"`
	TriggerMode    string  `json:"trigger_mode"`
	Threshold      int64   `json:"threshold"`
	OrderMode      string  `json:"order_mode"`
	Qty            int64   `json:"qty"`
	OnInsufficient string  `json:"on_insufficient"`
	Fired          int64   `json:"fired"`
	Failed         int64   `json:"failed"`
	CreatedDay     int     `json:"created_day"`
}

type AdaptKey struct {
	StoreID   int64
	ProductID string
}

type AdaptRow struct {
	StoreID      int64   `json:"store_id"`
	ProductID    string  `json:"product_id"`
	Forecast     float64 `json:"forecast"`
	Initial      float64 `json:"initial"`
	Samples      int     `json:"samples"`
	LastObserved float64 `json:"last_observed"`
	// Конверсия при текущей цене: сколько штук хотели купить и сколько купили.
	// Сбрасывается при смене цены — так прогноз для заказа сразу учитывает новую цену.
	ConvPrice  int64 `json:"conv_price"`
	ConvWanted int64 `json:"conv_wanted"`
	ConvBought int64 `json:"conv_bought"`
	dirty      bool
}

type AdaptConfig struct {
	Alpha      float64 `json:"alpha"`
	CoverDays  float64 `json:"cover_days"`
	SafetyDays float64 `json:"safety_days"`
	Enabled    bool    `json:"enabled"`
}

// convPriorWeight — «вес» априорной оценки конверсии в штуках: пока при новой
// цене накопилось меньше ~10 желаний купить, оценка опирается в основном на неё.
const convPriorWeight = 10

// priorConversion — оценка доли покупателей, согласных на цену, до появления данных.
// Это допущение системы (спрос с единичной эластичностью), а не скрытая истинная
// эластичность товара: настоящую конверсию система узнаёт из отказов «дорого».
func priorConversion(p *Product, price int64) float64 {
	if price <= p.BasePrice {
		return 1
	}
	r := float64(p.BasePrice) / float64(price)
	return r * r
}

// conversion — доля желаемого спроса, которая превращается в покупку при цене price.
// Счётчики относятся только к цене ConvPrice; при другой цене — только априорная оценка.
func (a *AdaptRow) conversion(p *Product, price int64) float64 {
	prior := priorConversion(p, price)
	if a.ConvPrice != price {
		return prior
	}
	return (float64(a.ConvBought) + convPriorWeight*prior) / (float64(a.ConvWanted) + convPriorWeight)
}

// observeWant учитывает одно желание покупателя купить qty штук при цене price.
func (a *AdaptRow) observeWant(price, qty int64, accepted bool) {
	if a.ConvPrice != price {
		a.ConvPrice, a.ConvWanted, a.ConvBought = price, 0, 0
	}
	a.ConvWanted += qty
	if accepted {
		a.ConvBought += qty
	}
	a.dirty = true
}

var DefaultAdaptConfig = AdaptConfig{Alpha: 0.3, CoverDays: 3, SafetyDays: 0.5, Enabled: true}

type State struct {
	Game     GameRow
	Stores   []*Store
	Rules    []*Rule
	Adapt    map[AdaptKey]*AdaptRow
	AdaptCfg AdaptConfig
	Orders   []*PendingOrder // заказы в пути
	// failedToday — чтобы правило, которому не хватает денег, не писало
	// отказ после каждого покупателя: фиксируем один отказ на правило+товар+магазин в час.
	failedAt map[string]int
}

func (s *State) store(id int64) *Store {
	for _, st := range s.Stores {
		if st.ID == id {
			return st
		}
	}
	return nil
}

var (
	ErrNotFound          = errors.New("не найдено")
	ErrInsufficientStock = errors.New("недостаточно товара")
	ErrInsufficientFunds = errors.New("недостаточно денег")
)

// UserError — ошибка, которую можно показать игроку как есть.
type UserError struct {
	Msg  string
	Kind error
}

func (e *UserError) Error() string { return e.Msg }
func (e *UserError) Unwrap() error { return e.Kind }

func userErr(kind error, format string, a ...any) error {
	return &UserError{Msg: fmt.Sprintf(format, a...), Kind: kind}
}

func NewEngine(db *sql.DB) (*Engine, error) {
	e := &Engine{db: db, now: time.Now}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM game`).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		if err := e.newGame(time.Now().UnixNano() % 1_000_000); err != nil {
			return nil, err
		}
	}
	if err := e.load(); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *Engine) DB() *sql.DB { return e.db }

// NewGame стирает всё и начинает заново (с заданным seed для воспроизводимости).
func (e *Engine) NewGame(seed int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := e.db.Exec(dropAll); err != nil {
		return err
	}
	if _, err := e.db.Exec(schema); err != nil {
		return err
	}
	if err := e.newGame(seed); err != nil {
		return err
	}
	return e.load()
}

func (e *Engine) newGame(seed int64) error {
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO game(id, day, hour, stage, seed) VALUES (1, 1, ?, 1, ?)`, OpenHour, seed); err != nil {
		return err
	}
	c := DefaultAdaptConfig
	if _, err := tx.Exec(`INSERT INTO adaptation_config(id, alpha, cover_days, safety_days, enabled) VALUES (1, ?, ?, ?, 1)`,
		c.Alpha, c.CoverDays, c.SafetyDays); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO stores(id, name, location, cash, initial_cash, opened_day) VALUES (1, 'Ларёк у остановки', 'stop', ?, ?, 1)`,
		StartCash, StartCash); err != nil {
		return err
	}
	if err := insertStockRows(tx, 1, "stop", 1); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO events(day, hour, kind, store_id, text) VALUES (1, ?, 'start', 1, ?)`,
		OpenHour, "Вы открыли ларёк у остановки. В кассе 5 000 ₽, полки пустые — закажите товар у поставщика."); err != nil {
		return err
	}
	return tx.Commit()
}

// insertStockRows добавляет товары этапа (stage) в магазин: остаток 0, цена — рекомендованная,
// и стартовый прогноз адаптации.
func insertStockRows(tx *sql.Tx, storeID int64, locID string, stage int) error {
	loc, _ := LocationByID(locID)
	for _, p := range Catalog {
		if p.Stage > stage {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO stock(store_id, product_id, qty, price, avg_cost) VALUES (?, ?, 0, ?, ?)`,
			storeID, p.ID, p.BasePrice, p.BuyPrice); err != nil {
			return err
		}
		init := planForecast(&p, stage, loc)
		if _, err := tx.Exec(`INSERT OR IGNORE INTO adaptation(store_id, product_id, forecast, initial) VALUES (?, ?, ?, ?)`,
			storeID, p.ID, init, init); err != nil {
			return err
		}
	}
	return nil
}

// planForecast — «план» спроса без учёта данных: плановое значение из каталога,
// умноженное на относительный трафик этапа. Предпочтения района план не знает —
// их адаптация выучит сама.
func planForecast(p *Product, stage int, loc *Location) float64 {
	mult := StageByLevel(stage).Traffic / Stages[0].Traffic
	if loc != nil {
		mult *= loc.Traffic
	}
	return round1(p.PlanDaily * mult)
}

func (e *Engine) load() error {
	st := &State{Adapt: map[AdaptKey]*AdaptRow{}, failedAt: map[string]int{}}
	g := &st.Game
	if err := e.db.QueryRow(`SELECT day, hour, stage, seed, owner_cash, next_cust FROM game WHERE id = 1`).
		Scan(&g.Day, &g.Hour, &g.Stage, &g.Seed, &g.OwnerCash, &g.NextCust); err != nil {
		return fmt.Errorf("load game: %w", err)
	}
	rows, err := e.db.Query(`SELECT id, name, location, cash, initial_cash, opened_day FROM stores ORDER BY id`)
	if err != nil {
		return err
	}
	for rows.Next() {
		s := &Store{Stock: map[string]*StockItem{}}
		if err := rows.Scan(&s.ID, &s.Name, &s.Location, &s.Cash, &s.InitialCash, &s.OpenedDay); err != nil {
			rows.Close()
			return err
		}
		st.Stores = append(st.Stores, s)
	}
	rows.Close()

	rows, err = e.db.Query(`SELECT store_id, product_id, qty, price, avg_cost FROM stock`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var sid int64
		it := &StockItem{}
		if err := rows.Scan(&sid, &it.ProductID, &it.Qty, &it.Price, &it.AvgCost); err != nil {
			rows.Close()
			return err
		}
		if s := st.store(sid); s != nil {
			s.Stock[it.ProductID] = it
		}
	}
	rows.Close()

	rows, err = e.db.Query(`SELECT id, store_id, product_id, enabled, trigger_mode, threshold, order_mode, qty, on_insufficient, fired, failed, created_day FROM rules ORDER BY id`)
	if err != nil {
		return err
	}
	for rows.Next() {
		r := &Rule{}
		var sid sql.NullInt64
		var pid sql.NullString
		if err := rows.Scan(&r.ID, &sid, &pid, &r.Enabled, &r.TriggerMode, &r.Threshold, &r.OrderMode, &r.Qty, &r.OnInsufficient, &r.Fired, &r.Failed, &r.CreatedDay); err != nil {
			rows.Close()
			return err
		}
		if sid.Valid {
			v := sid.Int64
			r.StoreID = &v
		}
		if pid.Valid {
			v := pid.String
			r.ProductID = &v
		}
		st.Rules = append(st.Rules, r)
	}
	rows.Close()

	rows, err = e.db.Query(`SELECT store_id, product_id, forecast, initial, samples, last_observed, conv_price, conv_wanted, conv_bought FROM adaptation`)
	if err != nil {
		return err
	}
	for rows.Next() {
		a := &AdaptRow{}
		if err := rows.Scan(&a.StoreID, &a.ProductID, &a.Forecast, &a.Initial, &a.Samples, &a.LastObserved, &a.ConvPrice, &a.ConvWanted, &a.ConvBought); err != nil {
			rows.Close()
			return err
		}
		st.Adapt[AdaptKey{a.StoreID, a.ProductID}] = a
	}
	rows.Close()

	if st.Orders, err = loadOrders(e.db); err != nil {
		return err
	}

	c := &st.AdaptCfg
	if err := e.db.QueryRow(`SELECT alpha, cover_days, safety_days, enabled FROM adaptation_config WHERE id = 1`).
		Scan(&c.Alpha, &c.CoverDays, &c.SafetyDays, &c.Enabled); err != nil {
		return fmt.Errorf("load adaptation config: %w", err)
	}
	if e.st != nil {
		st.failedAt = e.st.failedAt
	}
	e.st = st
	return nil
}

// txn — контекст одной команды: транзакция БД + изменяемое состояние.
type txn struct {
	e      *Engine
	tx     *sql.Tx
	st     *State
	opStmt *sql.Stmt
	lnStmt *sql.Stmt
	evStmt *sql.Stmt
	// collect — накопленные для клиента события (покупатели, срабатывания правил).
	visits  []Visit
	keepVis bool
	created int // сколько операций создано
	firedN  int
	failedN int
}

// do выполняет команду атомарно.
func (e *Engine) do(fn func(t *txn) error) error {
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	t := &txn{e: e, tx: tx, st: e.st}
	defer func() {
		if t.opStmt != nil {
			t.opStmt.Close()
			t.lnStmt.Close()
			t.evStmt.Close()
		}
	}()
	if err := t.prepare(); err != nil {
		tx.Rollback()
		return err
	}
	if err := fn(t); err != nil {
		tx.Rollback()
		if lerr := e.load(); lerr != nil {
			return fmt.Errorf("%w (и не удалось перечитать состояние: %v)", err, lerr)
		}
		return err
	}
	if err := t.flush(); err != nil {
		tx.Rollback()
		e.load()
		return err
	}
	if err := tx.Commit(); err != nil {
		e.load()
		return err
	}
	return nil
}

func (t *txn) prepare() error {
	var err error
	if t.opStmt, err = t.tx.Prepare(`INSERT INTO operations(store_id, day, hour, type, source, rule_id, cash_before, cash_delta, cash_after, amount, cogs, owner_delta, note, meta)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`); err != nil {
		return err
	}
	if t.lnStmt, err = t.tx.Prepare(`INSERT INTO op_lines(op_id, product_id, qty, qty_delta, unit_price, unit_cost, amount, stock_before, stock_after, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`); err != nil {
		return err
	}
	t.evStmt, err = t.tx.Prepare(`INSERT INTO events(day, hour, kind, store_id, op_id, rule_id, text, meta) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	return err
}

// flush записывает изменённое состояние (кассы, остатки, прогнозы) в БД.
// Операции пишутся сразу, а «текущие значения» — один раз в конце команды:
// так генерация тысяч операций не делает лишних UPDATE.
func (t *txn) flush() error {
	g := t.st.Game
	if _, err := t.tx.Exec(`UPDATE game SET day=?, hour=?, stage=?, owner_cash=?, next_cust=? WHERE id=1`,
		g.Day, g.Hour, g.Stage, g.OwnerCash, g.NextCust); err != nil {
		return err
	}
	for _, s := range t.st.Stores {
		if s.dirty {
			if _, err := t.tx.Exec(`UPDATE stores SET cash=?, name=? WHERE id=?`, s.Cash, s.Name, s.ID); err != nil {
				return err
			}
			s.dirty = false
		}
		for _, it := range s.Stock {
			if it.dirty {
				if _, err := t.tx.Exec(`UPDATE stock SET qty=?, price=?, avg_cost=? WHERE store_id=? AND product_id=?`,
					it.Qty, it.Price, it.AvgCost, s.ID, it.ProductID); err != nil {
					return err
				}
				it.dirty = false
			}
		}
	}
	for _, a := range t.st.Adapt {
		if a.dirty {
			if _, err := t.tx.Exec(`UPDATE adaptation SET forecast=?, initial=?, samples=?, last_observed=?, conv_price=?, conv_wanted=?, conv_bought=? WHERE store_id=? AND product_id=?`,
				a.Forecast, a.Initial, a.Samples, a.LastObserved, a.ConvPrice, a.ConvWanted, a.ConvBought, a.StoreID, a.ProductID); err != nil {
				return err
			}
			a.dirty = false
		}
	}
	for _, r := range t.st.Rules {
		if _, err := t.tx.Exec(`UPDATE rules SET fired=?, failed=? WHERE id=?`, r.Fired, r.Failed, r.ID); err != nil {
			return err
		}
	}
	return nil
}

// Op — операция до записи в журнал.
type Op struct {
	StoreID    int64
	Type       string
	Source     string
	RuleID     *int64
	CashDelta  int64
	Amount     int64
	COGS       int64
	OwnerDelta int64
	Note       string
	Meta       map[string]any
	Lines      []Line
	// AllowNegativeCash — только обязательные расходы (аренда, зарплата)
	// могут увести кассу в минус (кассовый разрыв). Остальное — нет.
	AllowNegativeCash bool
}

type Line struct {
	ProductID   string
	Qty         int64
	QtyDelta    int64
	UnitPrice   int64
	UnitCost    int64
	Amount      int64
	Reason      string
	stockBefore int64
	stockAfter  int64
}

// post — единственное место, где меняются деньги и остатки.
// Сначала всё проверяется, потом применяется: операция либо проходит целиком, либо не проходит.
func (t *txn) post(op *Op) (int64, error) {
	s := t.st.store(op.StoreID)
	if s == nil {
		return 0, userErr(ErrNotFound, "магазин %d не найден", op.StoreID)
	}
	// 1. Проверка остатков.
	for i := range op.Lines {
		l := &op.Lines[i]
		it, ok := s.Stock[l.ProductID]
		if !ok {
			return 0, userErr(ErrNotFound, "товар %q не продаётся в «%s»", l.ProductID, s.Name)
		}
		l.stockBefore = it.Qty
		l.stockAfter = it.Qty + l.QtyDelta
		if l.stockAfter < 0 {
			p, _ := ProductByID(l.ProductID)
			return 0, userErr(ErrInsufficientStock, "нельзя продать %d × %s: на полке только %d", l.Qty, p.Name, it.Qty)
		}
	}
	// Повторяющийся товар в одной операции — пересчитываем последовательно.
	seen := map[string]int64{}
	for i := range op.Lines {
		l := &op.Lines[i]
		if prev, ok := seen[l.ProductID]; ok {
			l.stockBefore = prev
			l.stockAfter = prev + l.QtyDelta
			if l.stockAfter < 0 {
				return 0, userErr(ErrInsufficientStock, "недостаточно товара %s", l.ProductID)
			}
		}
		seen[l.ProductID] = l.stockAfter
	}
	// 2. Проверка денег.
	cashBefore := s.Cash
	cashAfter := cashBefore + op.CashDelta
	if op.CashDelta < 0 && cashAfter < 0 && !op.AllowNegativeCash {
		return 0, userErr(ErrInsufficientFunds, "не хватает денег: нужно %s, в кассе %s", FormatRub(-op.CashDelta), FormatRub(cashBefore))
	}
	if t.st.Game.OwnerCash+op.OwnerDelta < 0 {
		return 0, userErr(ErrInsufficientFunds, "в личном кошельке только %s", FormatRub(t.st.Game.OwnerCash))
	}
	// 3. Применение.
	for i := range op.Lines {
		l := &op.Lines[i]
		it := s.Stock[l.ProductID]
		if l.QtyDelta > 0 && l.UnitCost > 0 {
			// средневзвешенная себестоимость
			it.AvgCost = (it.Qty*it.AvgCost + l.QtyDelta*l.UnitCost) / (it.Qty + l.QtyDelta)
		}
		it.Qty += l.QtyDelta
		if l.QtyDelta != 0 {
			it.dirty = true
		}
	}
	s.Cash = cashAfter
	s.dirty = s.dirty || op.CashDelta != 0
	t.st.Game.OwnerCash += op.OwnerDelta

	meta := []byte("{}")
	if len(op.Meta) > 0 {
		meta, _ = json.Marshal(op.Meta)
	}
	g := t.st.Game
	res, err := t.opStmt.Exec(op.StoreID, g.Day, g.Hour, op.Type, op.Source, op.RuleID, cashBefore, op.CashDelta, cashAfter,
		op.Amount, op.COGS, op.OwnerDelta, op.Note, string(meta))
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	for _, l := range op.Lines {
		if _, err := t.lnStmt.Exec(id, l.ProductID, l.Qty, l.QtyDelta, l.UnitPrice, l.UnitCost, l.Amount, l.stockBefore, l.stockAfter, l.Reason); err != nil {
			return 0, err
		}
	}
	t.created++
	return id, nil
}

func (t *txn) event(kind string, storeID *int64, opID *int64, ruleID *int64, text string, meta map[string]any) error {
	m := []byte("{}")
	if meta != nil {
		m, _ = json.Marshal(meta)
	}
	_, err := t.evStmt.Exec(t.st.Game.Day, t.st.Game.Hour, kind, storeID, opID, ruleID, text, string(m))
	return err
}

func ptr[T any](v T) *T { return &v }

func FormatRub(kop int64) string {
	neg := kop < 0
	if neg {
		kop = -kop
	}
	r := kop / 100
	k := kop % 100
	s := fmt.Sprintf("%d", r)
	// разделитель тысяч
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ' ')
		}
		out = append(out, c)
	}
	res := string(out)
	if k != 0 {
		res += fmt.Sprintf(",%02d", k)
	}
	if neg {
		res = "−" + res
	}
	return res + " ₽"
}

func round1(f float64) float64 {
	return float64(int64(f*10+0.5)) / 10
}

func sortedStores(st *State) []*Store {
	out := append([]*Store(nil), st.Stores...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
