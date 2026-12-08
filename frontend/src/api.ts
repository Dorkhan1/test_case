// Типы ответа Go-сервера и тонкий клиент. Все деньги — в копейках.

export interface Product {
  id: string; name: string; emoji: string; category: string
  buy_price: number; base_price: number; stage: number; plan_daily: number
}
export interface Stage {
  level: number; name: string; traffic: number; capacity: number; rent: number; salary: number
  max_rules: number; max_stores: number; unlocks: string[]; upgrade_cost: number; branch_capital: number
  lead_hours: number; delivery_fee: number
}
export interface Requirement { label: string; current: number; target: number; money: boolean; ok: boolean }
export interface Item {
  product_id: string; qty: number; price: number; avg_cost: number; in_transit: number
  forecast: number; initial_forecast: number; conversion: number; conversion_n: number; order_forecast: number; samples: number; last_observed: number; sold_today: number; lost_today: number
}
export interface StoreView {
  id: number; name: string; location: string; location_name: string; cash: number; initial_cash: number
  opened_day: number; items: Item[]; revenue_today: number
  reserved: number // зарезервировано под заказы в пути
}
export interface PendingOrder {
  id: number; store_id: number; product_id: string; qty: number; unit_cost: number; fee: number; source: string
  rule_id: number | null; placed_day: number; placed_hour: number; arrive_day: number; arrive_hour: number
}
export interface Rule {
  id: number; store_id: number | null; product_id: string | null; enabled: boolean
  trigger_mode: 'fixed' | 'forecast'; threshold: number; order_mode: 'fixed' | 'upto' | 'forecast'; qty: number
  on_insufficient: 'skip' | 'partial'; fired: number; failed: number; created_day: number; description: string
}
export interface AdaptConfig { alpha: number; cover_days: number; safety_days: number; enabled: boolean }
export interface Location { id: string; name: string; traffic: number; hint: string }
export interface GameState {
  game: { day: number; hour: number; stage: number; seed: number; owner_cash: number }
  stage: Stage; next_stage: Stage | null; stages: Stage[]; requirements: Requirement[]
  stores: StoreView[]; rules: Rule[]; adapt_config: AdaptConfig; products: Product[]; locations: Location[]
  total_cash: number; result_7: number; revenue_today: number; ops_count: number
  orders: PendingOrder[]
}
export interface VisitLine { product_id: string; qty: number; reason?: string }
export interface Visit {
  kind: 'customer' | 'delivery'; store_id: number; rule_id?: number
  bought: VisitLine[] | null; missed: VisitLine[] | null; amount: number; avatar: number
}
export interface AdvanceResult {
  hours: number; operations: number; rules_fired: number; rules_failed: number; days_closed: number
  visits: Visit[] | null; elapsed_ms: number
}
export interface OpLine {
  product_id: string; qty: number; qty_delta: number; unit_price: number; unit_cost: number; amount: number
  stock_before: number; stock_after: number; reason?: string
}
export interface Operation {
  id: number; store_id: number; day: number; hour: number; type: string; source: string; rule_id: number | null
  cash_before: number; cash_delta: number; cash_after: number; amount: number; cogs: number; owner_delta: number
  note: string; meta: Record<string, unknown>; lines: OpLine[]
}
export interface OpTotals {
  count: number; cash_delta: number; by_type: Record<string, number>; count_by_type: Record<string, number>
  qty_in: number; qty_out: number
}
export interface OpPage { items: Operation[]; totals: OpTotals }
export interface GameEvent {
  id: number; day: number; hour: number; kind: string; store_id: number | null; op_id: number | null
  rule_id: number | null; text: string; meta: Record<string, unknown>
}
export interface PnL {
  day_from: number; day_to: number; revenue: number; cogs: number; gross_profit: number; rent: number; salary: number
  delivery_fees: number; opex: number; result: number; purchases: number; investments: number; withdrawals: number; deposits: number
  transfers_in: number; transfers_out: number; cash_start: number; cash_end: number; cash_flow: number
  sales_count: number; lost_count: number; lost_amount: number; ops_count: number
}
export interface Check { name: string; explain: string; expected: string; actual: string; ok: boolean }
export interface DayStat {
  day: number; revenue: number; cogs: number; opex: number; result: number; checks: number
  lost_qty: number; withdrawn: number; cash_end: number
}
export interface AdaptLog {
  day: number; kind: string; sold: number; lost: number; lost_price: number; observed: number; old: number; new: number
}
export interface RulePreview {
  store_id: number; product_id: string; stock: number; in_transit: number; threshold: number; qty: number; forecast: number; fire: boolean
}
export interface RuleInput {
  store_id: number | null; product_id: string | null; enabled?: boolean
  trigger_mode: string; threshold: number; order_mode: string; qty: number; on_insufficient: string
}

export class ApiError extends Error {
  kind: string
  constructor(msg: string, kind: string) {
    super(msg)
    this.kind = kind
  }
}

async function req<T>(method: string, url: string, body?: unknown): Promise<T> {
  const r = await fetch(url, {
    method,
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  const data = await r.json().catch(() => ({}))
  if (!r.ok) throw new ApiError(data.error ?? `Ошибка ${r.status}`, data.kind ?? 'error')
  return data as T
}

type WithState = { op_id: number; state: GameState }

export const api = {
  state: () => req<GameState>('GET', '/api/state'),
  newGame: (seed?: number) => req<WithState>('POST', '/api/game/new', { seed: seed ?? 0 }),
  order: (store: number, product_id: string, qty: number) => req<WithState>('POST', `/api/stores/${store}/order`, { product_id, qty }),
  sell: (store: number, product_id: string, qty: number) => req<WithState>('POST', `/api/stores/${store}/sell`, { product_id, qty }),
  price: (store: number, product_id: string, price: number) => req<WithState>('POST', `/api/stores/${store}/price`, { product_id, price }),
  withdraw: (store: number, amount: number) => req<WithState>('POST', `/api/stores/${store}/withdraw`, { amount }),
  deposit: (store: number, amount: number) => req<WithState>('POST', `/api/stores/${store}/deposit`, { amount }),
  transfer: (from: number, to: number, amount: number) => req<WithState>('POST', '/api/transfer', { from, to, amount }),
  upgrade: (name: string, location: string) => req<WithState>('POST', '/api/upgrade', { name, location }),
  openBranch: (from_store: number, name: string, location: string) => req<WithState>('POST', '/api/branches', { from_store, name, location }),
  advance: (hours: number, visits: boolean) => req<{ result: AdvanceResult; state: GameState }>('POST', '/api/sim/advance', { hours, visits }),
  generate: (days: number) => req<{ result: AdvanceResult; state: GameState }>('POST', '/api/sim/generate', { days }),
  operations: (params: Record<string, string | number | undefined>) => {
    const q = new URLSearchParams()
    Object.entries(params).forEach(([k, v]) => { if (v !== undefined && v !== '') q.set(k, String(v)) })
    return req<OpPage>('GET', `/api/operations?${q}`)
  },
  events: (after = 0, kind = '', limit = 50) => req<GameEvent[]>('GET', `/api/events?after=${after}&kind=${kind}&limit=${limit}`),
  report: (store: number | null, from: number, to: number) =>
    req<PnL>('GET', `/api/report?from=${from}&to=${to}${store ? `&store=${store}` : ''}`),
  reconcile: () => req<Check[]>('GET', '/api/reconcile'),
  daily: (store: number | null) => req<DayStat[]>('GET', `/api/stats/daily${store ? `?store=${store}` : ''}`),
  createRule: (r: RuleInput) => req<WithState>('POST', '/api/rules', r),
  previewRule: (r: RuleInput) => req<RulePreview[]>('POST', '/api/rules/preview', r),
  updateRule: (id: number, r: RuleInput) => req<WithState>('PUT', `/api/rules/${id}`, r),
  deleteRule: (id: number) => req<WithState>('DELETE', `/api/rules/${id}`),
  adaptConfig: (c: AdaptConfig) => req<WithState>('PUT', '/api/adaptation/config', c),
  adaptReset: (with_config: boolean) => req<WithState>('POST', '/api/adaptation/reset', { with_config }),
  adaptHistory: (store: number, product: string) => req<AdaptLog[]>('GET', `/api/adaptation/history?store=${store}&product=${product}`),
}
