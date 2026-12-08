import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, ApiError, type GameEvent, type GameState, type Visit } from './api'
import { productMap, rub, time } from './format'
import Scene from './components/Scene'
import ProductsTable from './components/ProductsTable'
import OperationsTable, { OperationModal } from './components/OperationsTable'
import Finance from './components/Finance'
import Automation from './components/Automation'
import Adaptation from './components/Adaptation'
import Growth from './components/Growth'
import EventFeed from './components/EventFeed'
import { Toasts, type Toast } from './components/Toasts'

type Tab = 'shop' | 'ops' | 'finance' | 'auto' | 'adapt' | 'growth'
const TABS: { id: Tab; label: string; icon: string }[] = [
  { id: 'shop', label: 'Магазин', icon: '🏪' },
  { id: 'ops', label: 'Операции', icon: '📒' },
  { id: 'finance', label: 'Финансы', icon: '📊' },
  { id: 'auto', label: 'Автоматизация', icon: '🤖' },
  { id: 'adapt', label: 'Адаптация', icon: '🧠' },
  { id: 'growth', label: 'Развитие', icon: '🚀' },
]

export type Act = (
  p: Promise<{ state: GameState }>,
  opts?: { title?: string; storeId?: number; silent?: boolean },
) => Promise<boolean>

export interface Ctx {
  state: GameState
  storeId: number
  act: Act
  openOp: (id: number) => void
  toast: (t: Omit<Toast, 'id'>) => void
}

export default function App() {
  const [state, setState] = useState<GameState | null>(null)
  const [storeId, setStoreId] = useState(1)
  const [tab, setTab] = useState<Tab>(() => (localStorage.getItem('tab') as Tab) || 'shop')
  const [playing, setPlaying] = useState(false)
  const [speed, setSpeed] = useState(1)
  const [visits, setVisits] = useState<{ batch: number; items: Visit[]; duration: number }>({ batch: 0, items: [], duration: 0 })
  const [events, setEvents] = useState<GameEvent[]>([])
  const [toasts, setToasts] = useState<Toast[]>([])
  const [opModal, setOpModal] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [genDays, setGenDays] = useState(7)
  const lastEvent = useRef(0)
  const stateRef = useRef<GameState | null>(null)
  stateRef.current = state

  useEffect(() => { localStorage.setItem('tab', tab) }, [tab])

  const toast = useCallback((t: Omit<Toast, 'id'>) => {
    const id = Math.random()
    setToasts(ts => [...ts.slice(-4), { ...t, id }])
    setTimeout(() => setToasts(ts => ts.filter(x => x.id !== id)), t.kind === 'error' ? 9000 : 6000)
  }, [])

  const loadEvents = useCallback(async (reset = false) => {
    if (reset) { lastEvent.current = 0 }
    const ev = await api.events(lastEvent.current, '', 60)
    if (ev.length) {
      lastEvent.current = ev[0].id
      setEvents(prev => (reset ? ev : [...ev, ...prev]).slice(0, 200))
    } else if (reset) setEvents([])
  }, [])

  useEffect(() => {
    api.state().then(setState).catch(e => toast({ kind: 'error', title: 'Сервер недоступен', text: String(e) }))
    loadEvents(true)
  }, [loadEvents, toast])

  // Применить новое состояние и показать, что изменилось (деньги и остатки).
  const act: Act = useCallback(async (p, opts = {}) => {
    const before = stateRef.current
    try {
      const res = await p
      setState(res.state)
      loadEvents()
      if (!opts.silent && before) {
        const diff = describeDiff(before, res.state, opts.storeId)
        toast({ kind: 'ok', title: opts.title ?? 'Готово', text: diff })
      }
      return true
    } catch (e) {
      const msg = e instanceof ApiError ? e.message : String(e)
      toast({ kind: 'error', title: opts.title ? `${opts.title}: не выполнено` : 'Не выполнено', text: msg })
      return false
    }
  }, [loadEvents, toast])

  // Игровой цикл: раз в N секунд проходит один рабочий час.
  const tickMs = speed === 1 ? 3000 : speed === 2 ? 1500 : 700
  const ticking = useRef(false)
  useEffect(() => {
    if (!playing) return
    const run = async () => {
      if (ticking.current || document.hidden) return
      ticking.current = true
      try {
        const res = await api.advance(1, true)
        setState(res.state)
        setVisits(v => ({ batch: v.batch + 1, items: res.result.visits ?? [], duration: tickMs }))
        loadEvents()
      } catch (e) {
        setPlaying(false)
        toast({ kind: 'error', title: 'Симуляция остановлена', text: String(e) })
      } finally {
        ticking.current = false
      }
    }
    run()
    const t = setInterval(run, tickMs)
    return () => clearInterval(t)
  }, [playing, tickMs, loadEvents, toast])

  const step = async (hours: number) => {
    setBusy(true)
    const before = stateRef.current
    try {
      const res = await api.advance(hours, hours <= 2)
      setState(res.state)
      if (hours <= 2) setVisits(v => ({ batch: v.batch + 1, items: res.result.visits ?? [], duration: 2500 }))
      loadEvents()
      if (before && hours > 2) {
        toast({ kind: 'ok', title: `Прошло ${hours} ч`, text: `${res.result.operations} операций, правила сработали ${res.result.rules_fired} раз. ${describeDiff(before, res.state)}` })
      }
    } catch (e) {
      toast({ kind: 'error', title: 'Ошибка', text: String(e) })
    } finally {
      setBusy(false)
    }
  }

  const generate = async () => {
    setBusy(true)
    setPlaying(false)
    const before = stateRef.current
    try {
      const res = await api.generate(genDays)
      setState(res.state)
      loadEvents()
      const r = res.result
      toast({
        kind: 'ok', title: `Сгенерировано ${r.days_closed} дн. за ${r.elapsed_ms < 1000 ? `${r.elapsed_ms} мс` : `${(r.elapsed_ms / 1000).toFixed(1)} с`}`,
        text: `${r.operations.toLocaleString('ru')} операций · автозаказов ${r.rules_fired} · отказов ${r.rules_failed}. ${before ? describeDiff(before, res.state) : ''} Сверьте итоги во вкладке «Финансы».`,
      })
    } catch (e) {
      toast({ kind: 'error', title: 'Генерация не выполнена', text: String(e) })
    } finally {
      setBusy(false)
    }
  }

  const newGame = async () => {
    if (!confirm('Начать новую игру? Все магазины, операции, правила и выученные параметры будут удалены.')) return
    setPlaying(false)
    await act(api.newGame(), { silent: true })
    setStoreId(1)
    loadEvents(true)
    toast({ kind: 'ok', title: 'Новая игра', text: 'Ларёк у остановки, 5 000 ₽ в кассе, пустые полки.' })
  }

  const store = useMemo(() => state?.stores.find(s => s.id === storeId) ?? state?.stores[0], [state, storeId])
  if (!state || !store) return <div className="loading">Загрузка…</div>

  const ctx: Ctx = { state, storeId: store.id, act, openOp: setOpModal, toast }
  const isNight = state.game.hour >= 19
  const canUpgrade = state.next_stage && state.requirements.every(r => r.ok)

  return (
    <div className={`app ${isNight ? 'evening' : ''}`}>
      <header className="topbar">
        <div className="brand">
          <span className="logo">{state.game.stage === 1 ? '🛖' : state.game.stage === 2 ? '🏪' : '🏬'}</span>
          <div>
            <div className="brand-title">От ларька до сети</div>
            <div className="brand-stage">Этап {state.game.stage}: <b>{state.stage.name}</b>{canUpgrade && <button className="link pulse" onClick={() => setTab('growth')}>доступно расширение →</button>}</div>
          </div>
        </div>
        <div className="kpis">
          <Kpi label={state.stores.length > 1 ? `Касса: ${store.name}` : 'Касса магазина'} value={rub(store.cash)} tone={store.cash < 0 ? 'bad' : undefined}
            hint="Деньги бизнеса. Из них оплачиваются поставки, аренда и зарплата." />
          {store.reserved > 0 && <Kpi label={`🚚 В пути: ${state.orders.filter(o => o.store_id === store.id).length} зак.`} value={rub(store.reserved)}
            hint="Зарезервировано под заказы, которые ещё едут: товар + доставка. Спишется из кассы при приёмке, на новые заказы эти деньги не потратить." />}
          {state.stores.length > 1 && <Kpi label="Все кассы сети" value={rub(state.total_cash)} />}
          <Kpi label="👛 Личный кошелёк" value={rub(state.game.owner_cash)} tone="owner"
            hint="Деньги, которые вы забрали себе. Не входят в кассу и в результат бизнеса." />
          <Kpi label="Выручка сегодня" value={rub(state.revenue_today)} />
          <Kpi label="Результат за 7 дн." value={rub(state.result_7)} tone={state.result_7 < 0 ? 'bad' : 'good'}
            hint="Выручка − себестоимость проданного − аренда, зарплата и доставка за последние 7 полных дней" />
        </div>
        <div className="clock">
          <div className="clock-time">{time(state.game.day, state.game.hour)}</div>
          <div className="clock-controls">
            <button className={`btn ${playing ? 'btn-warn' : 'btn-primary'}`} onClick={() => setPlaying(p => !p)} disabled={busy}
              title="Игровое время идёт: каждый тик — один рабочий час">
              {playing ? '⏸ Пауза' : '▶ Играть'}
            </button>
            <select value={speed} onChange={e => setSpeed(+e.target.value)} title="Скорость">
              <option value={1}>1×</option><option value={2}>2×</option><option value={3}>4×</option>
            </select>
            <button className="btn" onClick={() => step(1)} disabled={busy || playing} title="Прожить один час">+1 ч</button>
            <button className="btn" onClick={() => step(22 - state.game.hour)} disabled={busy || playing} title="До закрытия: аренда, зарплата и обучение прогноза">До вечера</button>
          </div>
        </div>
      </header>

      {state.stores.length > 1 && (
        <nav className="store-switch">
          {state.stores.map(s => (
            <button key={s.id} className={s.id === store.id ? 'active' : ''} onClick={() => setStoreId(s.id)}>
              <b>{s.name}</b><span>{rub(s.cash)}</span>
            </button>
          ))}
        </nav>
      )}

      <nav className="tabs">
        {TABS.map(t => (
          <button key={t.id} className={tab === t.id ? 'active' : ''} onClick={() => setTab(t.id)}>
            <span className="tab-icon">{t.icon}</span><span className="tab-label">{t.label}</span>
          </button>
        ))}
      </nav>

      <div className="layout">
        <main className="content">
          {tab === 'shop' && (
            <>
              {state.ops_count < 3 && (
                <div className="tutorial">
                  <b>С чего начать:</b> 1) закажите товар у поставщика (кнопка 🚚 в таблице ниже) → 2) нажмите <b>▶ Играть</b> — придут покупатели →
                  3) настройте автозаказ во вкладке «Автоматизация» → 4) сгенерируйте несколько дней и сверьте итоги в «Финансах».
                </div>
              )}
              <Scene state={state} store={store} visits={visits} products={productMap(state)} />
              <ProductsTable ctx={ctx} store={store} />
            </>
          )}
          {tab === 'ops' && <OperationsTable ctx={ctx} />}
          {tab === 'finance' && <Finance ctx={ctx} store={store} />}
          {tab === 'auto' && <Automation ctx={ctx} />}
          {tab === 'adapt' && <Adaptation ctx={ctx} store={store} />}
          {tab === 'growth' && <Growth ctx={ctx} />}
        </main>
        <aside className="side">
          <section className="card gen">
            <h3>⚡ Большой поток операций</h3>
            <p className="muted small">Симулировать несколько игровых дней целиком: покупатели, автозаказы, аренда, обучение прогноза.</p>
            <div className="row">
              <select value={genDays} onChange={e => setGenDays(+e.target.value)}>
                {[1, 3, 7, 14, 30, 60].map(d => <option key={d} value={d}>{d} дн.</option>)}
              </select>
              <button className="btn btn-primary" onClick={generate} disabled={busy}>{busy ? 'Считаю…' : 'Сгенерировать'}</button>
            </div>
            <div className="muted small">В журнале: {state.ops_count.toLocaleString('ru')} операций</div>
          </section>
          <EventFeed events={events} products={productMap(state)} openOp={setOpModal} />
          <button className="btn btn-ghost small" onClick={newGame}>↺ Новая игра</button>
        </aside>
      </div>

      {opModal !== null && <OperationModal id={opModal} state={state} onClose={() => setOpModal(null)} />}
      <Toasts toasts={toasts} onClose={id => setToasts(ts => ts.filter(t => t.id !== id))} />
    </div>
  )
}

function Kpi({ label, value, tone, hint }: { label: string; value: string; tone?: 'good' | 'bad' | 'owner'; hint?: string }) {
  return (
    <div className={`kpi ${tone ?? ''}`} title={hint}>
      <div className="kpi-label">{label}</div>
      <div className="kpi-value">{value}</div>
    </div>
  )
}

/** Текстовое описание изменений денег и остатков между двумя состояниями. */
function describeDiff(a: GameState, b: GameState, storeId?: number): string {
  const parts: string[] = []
  const pm = productMap(b)
  for (const sb of b.stores) {
    if (storeId && sb.id !== storeId) continue
    const sa = a.stores.find(s => s.id === sb.id)
    if (!sa) { parts.push(`новая точка «${sb.name}»`); continue }
    const prefix = b.stores.length > 1 ? `${sb.name}: ` : ''
    if (sa.cash !== sb.cash) parts.push(`${prefix}касса ${rub(sa.cash)} → ${rub(sb.cash)}`)
    const stock: string[] = []
    for (const ib of sb.items) {
      const ia = sa.items.find(i => i.product_id === ib.product_id)
      const p = pm[ib.product_id]
      if (!ia) stock.push(`${p.emoji} новый товар`)
      else if (ia.qty !== ib.qty) stock.push(`${p.emoji} ${ia.qty} → ${ib.qty}`)
      else if (ib.in_transit > ia.in_transit) stock.push(`${p.emoji} заказано ${ib.in_transit - ia.in_transit} шт, едет`)
      else if (ia.price !== ib.price) stock.push(`${p.emoji} цена ${rub(ia.price)} → ${rub(ib.price)}`)
    }
    if (stock.length) parts.push(`${prefix}остатки: ${stock.slice(0, 6).join(', ')}${stock.length > 6 ? '…' : ''}`)
  }
  if (a.game.owner_cash !== b.game.owner_cash) parts.push(`кошелёк владельца ${rub(a.game.owner_cash)} → ${rub(b.game.owner_cash)}`)
  if (a.game.stage !== b.game.stage) parts.push(`новый этап: ${b.stage.name}`)
  return parts.join(' · ') || 'Деньги и остатки не изменились'
}
