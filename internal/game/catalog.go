package game

// Статические данные игры: товары, этапы развития, локации.
// Все деньги — в копейках (int64), чтобы суммы сходились до копейки.

type Product struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Emoji     string `json:"emoji"`
	Category  string `json:"category"`
	BuyPrice  int64  `json:"buy_price"`  // цена поставщика за штуку
	BasePrice int64  `json:"base_price"` // рекомендованная розничная цена
	Stage     int    `json:"stage"`      // с какого этапа товар доступен
	// Скрытая «истинная» модель спроса. Игрок и система адаптации её не видят —
	// адаптация должна выучить спрос по продажам.
	Popularity float64 `json:"-"`
	Season     float64 `json:"-"` // амплитуда 14-дневного цикла (0 — нет сезонности)
	Elasticity float64 `json:"-"` // чувствительность к цене
	// Плановый прогноз спроса (шт/день для точки с базовым трафиком) — с него
	// стартует адаптация и к нему возвращается при сбросе.
	PlanDaily float64 `json:"plan_daily"`
}

var Catalog = []Product{
	// Этап 1 — ларёк
	{ID: "water", Name: "Вода 0,5 л", Emoji: "💧", Category: "drinks", BuyPrice: 2500, BasePrice: 5000, Stage: 1, Popularity: 1.0, Elasticity: 1.2, PlanDaily: 15},
	{ID: "soda", Name: "Газировка", Emoji: "🥤", Category: "drinks", BuyPrice: 3500, BasePrice: 7000, Stage: 1, Popularity: 0.9, Season: 0.4, Elasticity: 1.4, PlanDaily: 15},
	{ID: "chips", Name: "Чипсы", Emoji: "🥔", Category: "snacks", BuyPrice: 4500, BasePrice: 9000, Stage: 1, Popularity: 0.75, Elasticity: 1.5, PlanDaily: 15},
	{ID: "choco", Name: "Шоколадка", Emoji: "🍫", Category: "snacks", BuyPrice: 4000, BasePrice: 8000, Stage: 1, Popularity: 0.6, Elasticity: 1.3, PlanDaily: 15},
	{ID: "gum", Name: "Жвачка", Emoji: "🍬", Category: "snacks", BuyPrice: 2000, BasePrice: 4500, Stage: 1, Popularity: 0.35, Elasticity: 1.0, PlanDaily: 15},
	// Этап 2 — магазин
	{ID: "bread", Name: "Хлеб", Emoji: "🍞", Category: "grocery", BuyPrice: 3000, BasePrice: 5500, Stage: 2, Popularity: 1.3, Elasticity: 0.8, PlanDaily: 20},
	{ID: "milk", Name: "Молоко", Emoji: "🥛", Category: "grocery", BuyPrice: 5500, BasePrice: 9000, Stage: 2, Popularity: 1.0, Elasticity: 0.9, PlanDaily: 20},
	{ID: "coffee", Name: "Кофе с собой", Emoji: "☕", Category: "drinks", BuyPrice: 6000, BasePrice: 15000, Stage: 2, Popularity: 1.2, Elasticity: 1.1, PlanDaily: 8},
	{ID: "banana", Name: "Бананы, кг", Emoji: "🍌", Category: "fresh", BuyPrice: 9000, BasePrice: 14000, Stage: 2, Popularity: 0.6, Elasticity: 1.2, PlanDaily: 20},
	{ID: "icecream", Name: "Мороженое", Emoji: "🍦", Category: "snacks", BuyPrice: 5000, BasePrice: 10000, Stage: 2, Popularity: 0.8, Season: 0.9, Elasticity: 1.4, PlanDaily: 15},
	// Этап 3 — сеть
	{ID: "eggs", Name: "Яйца, 10 шт", Emoji: "🥚", Category: "grocery", BuyPrice: 8000, BasePrice: 12000, Stage: 3, Popularity: 0.9, Elasticity: 0.8, PlanDaily: 15},
	{ID: "cheese", Name: "Сыр", Emoji: "🧀", Category: "fresh", BuyPrice: 25000, BasePrice: 39000, Stage: 3, Popularity: 0.45, Elasticity: 1.3, PlanDaily: 15},
	{ID: "sausage", Name: "Колбаса", Emoji: "🥓", Category: "fresh", BuyPrice: 28000, BasePrice: 45000, Stage: 3, Popularity: 0.4, Elasticity: 1.3, PlanDaily: 15},
	{ID: "juice", Name: "Сок 1 л", Emoji: "🧃", Category: "drinks", BuyPrice: 9000, BasePrice: 15000, Stage: 3, Popularity: 0.6, Season: 0.3, Elasticity: 1.2, PlanDaily: 15},
}

var catalogByID = func() map[string]*Product {
	m := make(map[string]*Product, len(Catalog))
	for i := range Catalog {
		m[Catalog[i].ID] = &Catalog[i]
	}
	return m
}()

func ProductByID(id string) (*Product, bool) {
	p, ok := catalogByID[id]
	return p, ok
}

// Stage — этап развития бизнеса и его параметры.
type Stage struct {
	Level         int      `json:"level"`
	Name          string   `json:"name"`
	Traffic       float64  `json:"traffic"`        // покупателей в день на точку с базовым трафиком
	Capacity      int64    `json:"capacity"`       // вместимость полки на один товар
	Rent          int64    `json:"rent"`           // аренда в день
	Salary        int64    `json:"salary"`         // зарплата продавца в день
	MaxRules      int      `json:"max_rules"`      // сколько правил автоматизации можно создать
	MaxStores     int      `json:"max_stores"`     // сколько точек можно иметь
	Unlocks       []string `json:"unlocks"`        // описание новых возможностей
	LeadHours     int      `json:"lead_hours"`     // через сколько рабочих часов приезжает заказ
	DeliveryFee   int64    `json:"delivery_fee"`   // стоимость одной доставки (операционный расход)
	UpgradeCost   int64    `json:"upgrade_cost"`   // стоимость перехода на этот этап (инвестиция)
	BranchCapital int64    `json:"branch_capital"` // стартовый капитал филиала, переводится из кассы
}

var Stages = []Stage{
	{Level: 1, Name: "Ларёк", Traffic: 60, Capacity: 40, Rent: 30000, Salary: 0, MaxRules: 2, MaxStores: 1,
		LeadHours: 3, DeliveryFee: 10000,
		Unlocks: []string{"5 товаров", "Полка на 40 шт", "До 2 правил автозаказа", "Торгуете сами — зарплаты нет", "Поставка через 3 ч, доставка 100 ₽"}},
	{Level: 2, Name: "Магазин", Traffic: 170, Capacity: 120, Rent: 150000, Salary: 100000, MaxRules: 10, MaxStores: 1,
		UpgradeCost: 1500000, LeadHours: 3, DeliveryFee: 20000,
		Unlocks: []string{"+5 товаров: хлеб, молоко, кофе, бананы, мороженое", "≈3× больше покупателей", "Полка на 120 шт", "До 10 правил автозаказа", "Продавец: зарплата 1 000 ₽/день, аренда 1 500 ₽/день", "Доставка крупнее: 200 ₽ за машину"}},
	{Level: 3, Name: "Торговая сеть", Traffic: 170, Capacity: 150, Rent: 150000, Salary: 100000, MaxRules: 30, MaxStores: 4,
		UpgradeCost: 3000000, BranchCapital: 2000000, LeadHours: 3, DeliveryFee: 20000,
		Unlocks: []string{"Филиалы в новых районах (до 4 точек)", "+4 товара: яйца, сыр, колбаса, сок", "Правила работают во всех точках сразу", "Переводы денег между точками", "Своя адаптация спроса в каждом районе"}},
}

func StageByLevel(l int) *Stage {
	if l < 1 {
		l = 1
	}
	if l > len(Stages) {
		l = len(Stages)
	}
	return &Stages[l-1]
}

// Условия перехода (проверяются в Requirements).
const (
	ReqStoreRevenue = 4000000 // общая выручка ларька ≥ 40 000 ₽
	ReqStoreDay     = 3       // не раньше 3-го дня
	ReqChainProfit7 = 4000000 // результат за последние 7 дней ≥ 40 000 ₽
	// Оборотные деньги после переезда: на первые закупки 10 товаров магазина.
	// Без них переезд обнуляет кассу, и новый магазин стоит с пустыми полками.
	StoreWorkingCapital = 1000000 // 10 000 ₽
	// Частичный автозаказ делается, только если товара в нём хотя бы на
	// MinOrderFeeRatio стоимостей доставки: машину ради пары штук не гоняют.
	MinOrderFeeRatio = 4
	StartCash        = 500000 // стартовые деньги ларька: 5 000 ₽
	OpenHour         = 8
	CloseHour        = 22
)

// Location — район точки. Влияет на трафик и на предпочтения покупателей.
type Location struct {
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	Traffic float64            `json:"traffic"`
	Prefs   map[string]float64 `json:"-"`
	Hint    string             `json:"hint"`
}

var Locations = []Location{
	{ID: "stop", Name: "У остановки", Traffic: 1.0, Prefs: map[string]float64{}, Hint: "Стартовая точка, спрос ровный"},
	{ID: "suburb", Name: "Спальный район", Traffic: 0.9, Prefs: map[string]float64{"grocery": 1.7, "snacks": 0.7, "drinks": 0.8}, Hint: "Любят хлеб, молоко, яйца"},
	{ID: "office", Name: "Бизнес-центр", Traffic: 1.1, Prefs: map[string]float64{"drinks": 1.8, "grocery": 0.5, "fresh": 0.7}, Hint: "Кофе и напитки, мало бакалеи"},
	{ID: "station", Name: "Вокзал", Traffic: 1.3, Prefs: map[string]float64{"snacks": 1.5, "drinks": 1.4, "fresh": 0.5}, Hint: "Много людей, перекусы в дорогу"},
}

func LocationByID(id string) (*Location, bool) {
	for i := range Locations {
		if Locations[i].ID == id {
			return &Locations[i], true
		}
	}
	return nil, false
}

// Почасовой профиль трафика (8:00–21:00), сумма весов нормируется.
var hourProfile = []float64{0.5, 0.8, 0.9, 1.0, 1.3, 1.3, 1.0, 0.9, 1.0, 1.2, 1.5, 1.4, 1.0, 0.6}

func hourShare(h int) float64 {
	i := h - OpenHour
	if i < 0 || i >= len(hourProfile) {
		return 0
	}
	sum := 0.0
	for _, w := range hourProfile {
		sum += w
	}
	return hourProfile[i] / sum
}

// Типы операций.
const (
	OpOrderPlaced = "order_placed"   // заказ оформлен: деньги резервируются, запас и касса не меняются
	OpDelivery    = "delivery"       // поставка приехала: запас +, деньги −
	OpSale        = "sale"           // продажа: запас −, деньги +
	OpLostSale    = "lost_sale"      // покупатель не купил (нет товара / дорого): ничего не меняется
	OpExpense     = "expense"        // аренда, зарплата: деньги −
	OpWithdrawal  = "withdrawal"     // владелец забрал деньги: касса −, кошелёк владельца +
	OpDeposit     = "deposit"        // владелец вложил свои деньги: кошелёк −, касса +
	OpInvestment  = "investment"     // переезд/открытие филиала: деньги −
	OpTransferOut = "transfer_out"   // перевод в другую точку
	OpTransferIn  = "transfer_in"    // перевод из другой точки
	OpOrderReject = "order_rejected" // заказ не проведён: не хватило денег (у правила или к приезду машины)
	OpPriceChange = "price_change"   // смена цены: деньги и запас не меняются
)

// Источники операций.
const (
	SrcPlayer   = "player"
	SrcCustomer = "customer"
	SrcRule     = "rule"
	SrcSystem   = "system"
)
