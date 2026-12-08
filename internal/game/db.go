package game

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // чистый Go, без CGO
)

const schema = `
CREATE TABLE IF NOT EXISTS game (
	id          INTEGER PRIMARY KEY CHECK (id = 1),
	day         INTEGER NOT NULL,
	hour        INTEGER NOT NULL,
	stage       INTEGER NOT NULL,
	seed        INTEGER NOT NULL,
	owner_cash  INTEGER NOT NULL DEFAULT 0 CHECK (owner_cash >= 0),
	next_cust   INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS stores (
	id           INTEGER PRIMARY KEY,
	name         TEXT NOT NULL,
	location     TEXT NOT NULL,
	cash         INTEGER NOT NULL,
	initial_cash INTEGER NOT NULL,
	opened_day   INTEGER NOT NULL
);

-- Остатки и цены по каждому магазину. Отрицательный остаток запрещён на уровне БД.
CREATE TABLE IF NOT EXISTS stock (
	store_id   INTEGER NOT NULL REFERENCES stores(id),
	product_id TEXT    NOT NULL,
	qty        INTEGER NOT NULL CHECK (qty >= 0),
	price      INTEGER NOT NULL CHECK (price > 0),
	avg_cost   INTEGER NOT NULL CHECK (avg_cost >= 0),
	PRIMARY KEY (store_id, product_id)
);

-- Журнал операций. Каждая хранит деньги до/после — по ним видна непрерывность.
CREATE TABLE IF NOT EXISTS operations (
	id          INTEGER PRIMARY KEY,
	store_id    INTEGER NOT NULL REFERENCES stores(id),
	day         INTEGER NOT NULL,
	hour        INTEGER NOT NULL,
	type        TEXT    NOT NULL,
	source      TEXT    NOT NULL,
	rule_id     INTEGER,
	cash_before INTEGER NOT NULL,
	cash_delta  INTEGER NOT NULL,
	cash_after  INTEGER NOT NULL,
	amount      INTEGER NOT NULL DEFAULT 0, -- сумма операции (выручка, стоимость партии, расход…)
	cogs        INTEGER NOT NULL DEFAULT 0, -- себестоимость проданного (для продаж)
	owner_delta INTEGER NOT NULL DEFAULT 0, -- изменение кошелька владельца
	note        TEXT    NOT NULL DEFAULT '',
	meta        TEXT    NOT NULL DEFAULT '{}',
	CHECK (cash_after = cash_before + cash_delta)
);
CREATE INDEX IF NOT EXISTS ops_store ON operations(store_id, id);
CREATE INDEX IF NOT EXISTS ops_type  ON operations(type, id);
CREATE INDEX IF NOT EXISTS ops_day   ON operations(day, store_id);
CREATE INDEX IF NOT EXISTS ops_rule  ON operations(rule_id) WHERE rule_id IS NOT NULL;

-- Строки операции: какой товар, сколько, как изменился остаток.
CREATE TABLE IF NOT EXISTS op_lines (
	op_id        INTEGER NOT NULL REFERENCES operations(id),
	product_id   TEXT    NOT NULL,
	qty          INTEGER NOT NULL,           -- количество в операции (всегда ≥ 0)
	qty_delta    INTEGER NOT NULL,           -- изменение остатка
	unit_price   INTEGER NOT NULL DEFAULT 0,
	unit_cost    INTEGER NOT NULL DEFAULT 0,
	amount       INTEGER NOT NULL DEFAULT 0,
	stock_before INTEGER NOT NULL,
	stock_after  INTEGER NOT NULL CHECK (stock_after >= 0),
	reason       TEXT    NOT NULL DEFAULT '',
	CHECK (stock_after = stock_before + qty_delta)
);
CREATE INDEX IF NOT EXISTS lines_op   ON op_lines(op_id);
CREATE INDEX IF NOT EXISTS lines_prod ON op_lines(product_id, op_id);

-- Заказы поставщику. Пока заказ в пути (pending), его сумма зарезервирована в кассе.
-- arrive_tick — номер рабочего часа с начала игры, когда машина приедет.
CREATE TABLE IF NOT EXISTS orders (
	id           INTEGER PRIMARY KEY,
	store_id     INTEGER NOT NULL REFERENCES stores(id),
	product_id   TEXT    NOT NULL,
	qty          INTEGER NOT NULL CHECK (qty > 0),
	unit_cost    INTEGER NOT NULL,
	fee          INTEGER NOT NULL,
	source       TEXT    NOT NULL,
	rule_id      INTEGER,
	placed_day   INTEGER NOT NULL,
	placed_hour  INTEGER NOT NULL,
	arrive_tick  INTEGER NOT NULL,
	status       TEXT    NOT NULL DEFAULT 'pending', -- pending | delivered | rejected
	placed_op_id INTEGER,
	done_op_id   INTEGER,
	meta         TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS orders_status ON orders(status, arrive_tick);

CREATE TABLE IF NOT EXISTS rules (
	id              INTEGER PRIMARY KEY,
	store_id        INTEGER,          -- NULL = все магазины
	product_id      TEXT,             -- NULL = все товары
	enabled         INTEGER NOT NULL DEFAULT 1,
	trigger_mode    TEXT NOT NULL,    -- fixed | forecast
	threshold       INTEGER NOT NULL DEFAULT 0,
	order_mode      TEXT NOT NULL,    -- fixed | upto | forecast
	qty             INTEGER NOT NULL DEFAULT 0,
	on_insufficient TEXT NOT NULL,    -- skip | partial
	fired           INTEGER NOT NULL DEFAULT 0,
	failed          INTEGER NOT NULL DEFAULT 0,
	created_day     INTEGER NOT NULL
);

-- Выученные параметры адаптации (прогноз спроса по магазину и товару).
CREATE TABLE IF NOT EXISTS adaptation (
	store_id      INTEGER NOT NULL,
	product_id    TEXT    NOT NULL,
	forecast      REAL    NOT NULL,
	initial       REAL    NOT NULL,
	samples       INTEGER NOT NULL DEFAULT 0,
	last_observed REAL    NOT NULL DEFAULT 0,
	conv_price    INTEGER NOT NULL DEFAULT 0, -- цена, при которой копится статистика конверсии
	conv_wanted   INTEGER NOT NULL DEFAULT 0, -- сколько штук хотели купить при этой цене
	conv_bought   INTEGER NOT NULL DEFAULT 0, -- сколько из них купили (не отказались из-за цены)
	PRIMARY KEY (store_id, product_id)
);

CREATE TABLE IF NOT EXISTS adaptation_config (
	id          INTEGER PRIMARY KEY CHECK (id = 1),
	alpha       REAL NOT NULL,
	cover_days  REAL NOT NULL,
	safety_days REAL NOT NULL,
	enabled     INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS adaptation_log (
	id         INTEGER PRIMARY KEY,
	day        INTEGER NOT NULL,
	store_id   INTEGER NOT NULL,
	product_id TEXT    NOT NULL,
	kind       TEXT    NOT NULL,  -- update | reset
	sold       REAL    NOT NULL DEFAULT 0,
	lost       REAL    NOT NULL DEFAULT 0,
	lost_price REAL    NOT NULL DEFAULT 0,
	observed   REAL    NOT NULL DEFAULT 0,
	old_value  REAL    NOT NULL,
	new_value  REAL    NOT NULL
);
CREATE INDEX IF NOT EXISTS alog_sp ON adaptation_log(store_id, product_id, id);

-- Лента событий для игрока: срабатывания правил, переходы, сбросы.
CREATE TABLE IF NOT EXISTS events (
	id       INTEGER PRIMARY KEY,
	day      INTEGER NOT NULL,
	hour     INTEGER NOT NULL,
	kind     TEXT    NOT NULL,
	store_id INTEGER,
	op_id    INTEGER,
	rule_id  INTEGER,
	text     TEXT    NOT NULL,
	meta     TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS events_kind ON events(kind, id);
`

func OpenDB(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Одно соединение: игра однопользовательская, все записи сериализуются
	// мьютексом движка, а SQLite так не упирается в блокировки.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

// migrate добавляет колонки, появившиеся после первой версии, в старые сохранения.
func migrate(db *sql.DB) error {
	add := []struct{ table, column, def string }{
		{"adaptation", "conv_price", "INTEGER NOT NULL DEFAULT 0"},
		{"adaptation", "conv_wanted", "INTEGER NOT NULL DEFAULT 0"},
		{"adaptation", "conv_bought", "INTEGER NOT NULL DEFAULT 0"},
		{"adaptation_log", "lost_price", "REAL NOT NULL DEFAULT 0"},
	}
	for _, a := range add {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, a.table, a.column).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", a.table, a.column, a.def)); err != nil {
				return err
			}
		}
	}
	return nil
}

const dropAll = `
DROP TABLE IF EXISTS op_lines; DROP TABLE IF EXISTS operations; DROP TABLE IF EXISTS orders; DROP TABLE IF EXISTS stock;
DROP TABLE IF EXISTS stores; DROP TABLE IF EXISTS rules; DROP TABLE IF EXISTS adaptation;
DROP TABLE IF EXISTS adaptation_config; DROP TABLE IF EXISTS adaptation_log; DROP TABLE IF EXISTS events;
DROP TABLE IF EXISTS game;`
