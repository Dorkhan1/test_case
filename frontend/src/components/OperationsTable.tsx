import { useEffect, useState } from 'react'
import { api, type GameState, type Operation, type OpPage } from '../api'
import type { Ctx } from '../App'
import { OP_TYPES, SOURCES, productMap, rub, signed, time } from '../format'

export interface OpFilters {
  store: string; type: string; source: string; product: string; rule: string
  day_from: string; day_to: string; q: string
}
const EMPTY: OpFilters = { store: '', type: '', source: '', product: '', rule: '', day_from: '', day_to: '', q: '' }
const PAGE = 100

/**
 * Журнал операций. Фильтрация, поиск и итоги считаются на сервере (SQL),
 * поэтому таблица остаётся быстрой и при сотнях тысяч записей:
 * клиент получает только страницу и итоги по всей выборке.
 */
export default function OperationsTable({ ctx, preset, compact, title }: {
  ctx: Ctx; preset?: Partial<OpFilters>; compact?: boolean; title?: string
}) {
  const { state, openOp } = ctx
  const pm = productMap(state)
  const [f, setF] = useState<OpFilters>({ ...EMPTY, ...preset })
  const [debouncedQ, setDebouncedQ] = useState(f.q)
  const [page, setPage] = useState(0)
  const [data, setData] = useState<OpPage | null>(null)
  const [loading, setLoading] = useState(false)

  useEffect(() => { const t = setTimeout(() => setDebouncedQ(f.q), 300); return () => clearTimeout(t) }, [f.q])
  useEffect(() => { setPage(0) }, [f.store, f.type, f.source, f.product, f.rule, f.day_from, f.day_to, debouncedQ])

  useEffect(() => {
    let cancel = false
    setLoading(true)
    api.operations({ ...f, q: debouncedQ, limit: compact ? 15 : PAGE, offset: page * (compact ? 15 : PAGE) })
      .then(d => { if (!cancel) setData(d) })
      .finally(() => { if (!cancel) setLoading(false) })
    return () => { cancel = true }
    // перезагрузка и при изменении состояния игры (новые операции)
  }, [f.store, f.type, f.source, f.product, f.rule, f.day_from, f.day_to, debouncedQ, page, state.ops_count, compact]) // eslint-disable-line

  const set = (k: keyof OpFilters) => (e: { target: { value: string } }) => setF(x => ({ ...x, [k]: e.target.value }))
  const multi = state.stores.length > 1
  const t = data?.totals
  const filtered = Object.entries(f).some(([k, v]) => v !== '' && v !== (preset as Record<string, string> | undefined)?.[k])
  const pageSize = compact ? 15 : PAGE

  // Сверка выборки с текущим состоянием: если фильтр — только магазин, Σ движений должна дать текущую кассу.
  const onlyStore = !f.type && !f.source && !f.product && !f.rule && !f.day_from && !f.day_to && !debouncedQ
  const reconStores = onlyStore ? (f.store ? state.stores.filter(s => String(s.id) === f.store) : state.stores) : []
  const initial = reconStores.reduce((s, x) => s + x.initial_cash, 0)
  const current = reconStores.reduce((s, x) => s + x.cash, 0)

  return (
    <section className="card">
      <div className="card-head">
        <h2>{title ?? '📒 Журнал операций'}</h2>
        {!compact && <span className="muted small">Нажмите на строку — увидите, как операция изменила остатки и деньги</span>}
      </div>
      {!compact && (
        <div className="filters wrap">
          <input placeholder="🔍 Поиск: товар, описание или #номер" value={f.q} onChange={set('q')} className="grow" />
          {multi && (
            <select value={f.store} onChange={set('store')}>
              <option value="">Все магазины</option>
              {state.stores.map(s => <option key={s.id} value={s.id}>{s.name}</option>)}
            </select>
          )}
          <select value={f.type} onChange={set('type')}>
            <option value="">Все типы</option>
            {Object.entries(OP_TYPES).map(([k, v]) => <option key={k} value={k}>{v.icon} {v.label}</option>)}
            <option value="sale,lost_sale">💰+😞 Продажи и отказы</option>
            <option value="withdrawal,deposit">👛 Деньги владельца</option>
          </select>
          <select value={f.source} onChange={set('source')}>
            <option value="">Любой источник</option>
            {Object.entries(SOURCES).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </select>
          <select value={f.product} onChange={set('product')}>
            <option value="">Все товары</option>
            {state.products.filter(p => p.stage <= state.game.stage).map(p => <option key={p.id} value={p.id}>{p.emoji} {p.name}</option>)}
          </select>
          <select value={f.rule} onChange={set('rule')}>
            <option value="">Любое правило</option>
            {state.rules.map(r => <option key={r.id} value={r.id}>Правило #{r.id}</option>)}
          </select>
          <input type="number" min={1} placeholder="день с" value={f.day_from} onChange={set('day_from')} className="day-input" />
          <input type="number" min={1} placeholder="по" value={f.day_to} onChange={set('day_to')} className="day-input" />
          {filtered && <button className="btn btn-ghost" onClick={() => setF({ ...EMPTY, ...preset })}>Сбросить</button>}
        </div>
      )}

      {t && (
        <div className="totals">
          <div><span>Операций</span><b>{t.count.toLocaleString('ru')}</b></div>
          <div title="Сумма изменений денег по всем отобранным операциям"><span>Δ денег</span><b className={t.cash_delta < 0 ? 'bad' : 'good'}>{rub(t.cash_delta, { sign: true })}</b></div>
          {t.by_type.sale !== undefined && <div><span>Выручка ({t.count_by_type.sale})</span><b>{rub(t.by_type.sale)}</b></div>}
          {t.by_type.delivery !== undefined && <div><span>Поставки ({t.count_by_type.delivery})</span><b>{rub(t.by_type.delivery)}</b></div>}
          {t.by_type.expense !== undefined && <div><span>Расходы</span><b>{rub(t.by_type.expense)}</b></div>}
          {t.by_type.withdrawal !== undefined && <div><span>Забрал владелец</span><b>{rub(t.by_type.withdrawal)}</b></div>}
          {t.by_type.lost_sale !== undefined && <div><span>Упущено ({t.count_by_type.lost_sale})</span><b className="muted">{rub(t.by_type.lost_sale)}</b></div>}
          <div title="Сколько штук пришло и ушло с полок"><span>Товар: приход / расход</span><b>+{t.qty_in.toLocaleString('ru')} / −{t.qty_out.toLocaleString('ru')}</b></div>
          {onlyStore && !compact && (
            <div className={`recon ${initial + t.cash_delta === current ? 'ok' : 'bad'}`} title="Начальные деньги + сумма движений по журналу = текущая касса">
              <span>Сверка с кассой</span>
              <b>{rub(initial)} {t.cash_delta < 0 ? '−' : '+'} {rub(Math.abs(t.cash_delta))} = {rub(initial + t.cash_delta)} {initial + t.cash_delta === current ? '✓' : `≠ ${rub(current)}`}</b>
            </div>
          )}
        </div>
      )}

      <div className={`table-wrap ops-wrap ${loading ? 'loading-dim' : ''}`}>
        <table className="table ops">
          <thead>
            <tr>
              <th>#</th><th>Время</th>{multi && <th>Магазин</th>}<th>Тип</th><th>Источник</th><th>Описание</th>
              <th>Товары (остаток до → после)</th><th className="num">Деньги до → после</th><th className="num">Δ денег</th>
            </tr>
          </thead>
          <tbody>
            {data?.items.map(op => <OpRow key={op.id} op={op} state={state} multi={multi} onClick={() => openOp(op.id)} pm={pm} />)}
            {data && data.items.length === 0 && <tr><td colSpan={9} className="empty">Операций нет</td></tr>}
          </tbody>
        </table>
      </div>
      {t && t.count > pageSize && (
        <div className="pager">
          <button className="btn btn-sm" disabled={page === 0} onClick={() => setPage(0)}>« Первая</button>
          <button className="btn btn-sm" disabled={page === 0} onClick={() => setPage(p => p - 1)}>‹ Новее</button>
          <span>{(page * pageSize + 1).toLocaleString('ru')}–{Math.min((page + 1) * pageSize, t.count).toLocaleString('ru')} из {t.count.toLocaleString('ru')}</span>
          <button className="btn btn-sm" disabled={(page + 1) * pageSize >= t.count} onClick={() => setPage(p => p + 1)}>Старее ›</button>
          <button className="btn btn-sm" disabled={(page + 1) * pageSize >= t.count} onClick={() => setPage(Math.floor((t.count - 1) / pageSize))}>Последняя »</button>
        </div>
      )}
    </section>
  )
}

function OpRow({ op, state, multi, onClick, pm }: {
  op: Operation; state: GameState; multi: boolean; onClick: () => void; pm: ReturnType<typeof productMap>
}) {
  const ty = OP_TYPES[op.type] ?? { label: op.type, icon: '•', color: 'var(--muted)' }
  const store = state.stores.find(s => s.id === op.store_id)
  return (
    <tr onClick={onClick} className="clickable">
      <td className="muted">{op.id}</td>
      <td className="nowrap">{op.day} · {String(op.hour).padStart(2, '0')}:00</td>
      {multi && <td className="nowrap small">{store?.name}</td>}
      <td><span className="badge" style={{ borderColor: ty.color, color: ty.color }}>{ty.icon} {ty.label}</span></td>
      <td className="nowrap small">{SOURCES[op.source] ?? op.source}{op.rule_id ? ` #${op.rule_id}` : ''}</td>
      <td className="note">{op.note}</td>
      <td className="lines">
        {op.lines.slice(0, 3).map((l, i) => (
          <span key={i} className="line-chip" title={l.reason}>
            {pm[l.product_id]?.emoji}{l.qty_delta !== 0 ? <> {signed(l.qty_delta)} <small>({l.stock_before}→{l.stock_after})</small></> : <> {l.qty}{l.reason ? <small> {l.reason}</small> : null}</>}
          </span>
        ))}
        {op.lines.length > 3 && <span className="muted small">+{op.lines.length - 3}</span>}
      </td>
      <td className="num nowrap small">{rub(op.cash_before)} → {rub(op.cash_after)}</td>
      <td className={`num nowrap ${op.cash_delta > 0 ? 'good' : op.cash_delta < 0 ? 'bad' : 'muted'}`}><b>{op.cash_delta === 0 ? '0' : rub(op.cash_delta, { sign: true })}</b></td>
    </tr>
  )
}

/** Подробности операции: что изменилось в остатках и деньгах, почему (для правил). */
export function OperationModal({ id, state, onClose }: { id: number; state: GameState; onClose: () => void }) {
  const [op, setOp] = useState<Operation | null>(null)
  const pm = productMap(state)
  useEffect(() => { api.operations({ q: `#${id}` }).then(d => setOp(d.items[0] ?? null)) }, [id])
  useEffect(() => {
    const h = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
    window.addEventListener('keydown', h)
    return () => window.removeEventListener('keydown', h)
  }, [onClose])
  const ty = op ? OP_TYPES[op.type] : null
  const meta = (op?.meta ?? {}) as Record<string, unknown>
  return (
    <div className="modal-bg" onClick={onClose}>
      <div className="modal" onClick={e => e.stopPropagation()}>
        <button className="modal-close" onClick={onClose}>✕</button>
        {!op ? <p>Загрузка…</p> : (
          <>
            <h2>{ty?.icon} Операция #{op.id}: {ty?.label}</h2>
            <p className="muted">{time(op.day, op.hour)} · {state.stores.find(s => s.id === op.store_id)?.name} · источник: {SOURCES[op.source]}{op.rule_id ? ` (правило #${op.rule_id})` : ''}</p>
            <p><b>{op.note}</b></p>
            <div className="op-money">
              <div><span>Касса до</span><b>{rub(op.cash_before)}</b></div>
              <div className="arrow">{op.cash_delta === 0 ? '=' : op.cash_delta > 0 ? '+' : '−'}<b>{rub(Math.abs(op.cash_delta))}</b></div>
              <div><span>Касса после</span><b>{rub(op.cash_after)}</b></div>
              {op.owner_delta !== 0 && <div><span>Кошелёк владельца</span><b className="owner">{rub(op.owner_delta, { sign: true })}</b></div>}
              {op.type === 'sale' && <div><span>Себестоимость</span><b>{rub(op.cogs)}</b></div>}
              {op.type === 'sale' && <div><span>Прибыль с чека</span><b className="good">{rub(op.amount - op.cogs)}</b></div>}
            </div>
            {op.lines.length > 0 && (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th>Товар</th><th className="num">Кол-во</th><th className="num">Цена</th><th className="num">Себест.</th><th className="num">Сумма</th><th>Остаток до → после</th><th>Причина</th></tr></thead>
                  <tbody>
                    {op.lines.map((l, i) => (
                      <tr key={i}>
                        <td>{pm[l.product_id]?.emoji} {pm[l.product_id]?.name}</td>
                        <td className="num">{l.qty_delta !== 0 ? signed(l.qty_delta) : l.qty}</td>
                        <td className="num">{rub(l.unit_price)}</td>
                        <td className="num muted">{l.unit_cost ? rub(l.unit_cost) : '—'}</td>
                        <td className="num">{rub(l.amount)}</td>
                        <td>{l.stock_before} → <b>{l.stock_after}</b></td>
                        <td className="muted small">{l.reason || (l.qty_delta === 0 && op.type !== 'price_change' ? 'остаток не менялся' : '')}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {op.source === 'rule' && (
              <div className="why">
                <h4>🤖 Почему сработало правило</h4>
                <p className="small">{String(meta.rule ?? '')}</p>
                <ul className="small">
                  <li>В момент проверки на полке: <b>{String(meta.stock)}</b>, уже в пути: <b>{String(meta.in_transit ?? 0)}</b> — сумма сравнивается с порогом <b>{String(meta.threshold)}</b></li>
                  <li>Прогноз спроса в этот момент: <b>{String(meta.forecast)}</b> шт/день{meta.target ? <>, цель: <b>{String(meta.target)}</b> шт</> : null}</li>
                  <li>Хотели заказать: <b>{String(meta.requested)}</b> шт{meta.partial ? ' — денег хватило только на часть' : ''}</li>
                  {meta.reserve !== undefined && <li>Не трогали резерв на аренду и зарплату ({rub(Number(meta.reserve))}) и деньги под другие заказы в пути ({rub(Number(meta.reserved_orders ?? 0))})</li>}
                  {meta.order_id !== undefined && op.type === 'delivery' && <li>Заказ #{String(meta.order_id)} оформлен в день {String(meta.placed_day)}, {String(meta.placed_hour).padStart(2, '0')}:00 и приехал сейчас</li>}
                </ul>
                <p className="muted small">Прогноз записан в момент операции. Если позже адаптацию сбросить или она выучит другое значение, эта операция не изменится.</p>
              </div>
            )}
            {op.type === 'order_rejected' && <p className="warn">Заказ не проведён: свободных денег было меньше стоимости партии с доставкой (или к приезду машины касса опустела). Остатки и деньги не изменились — эта запись только фиксирует отказ.</p>}
            {op.type === 'order_placed' && <p className="muted">Заказ оформлен: товар в пути, его сумма с доставкой зарезервирована. Касса и остатки изменятся при приёмке — это будет отдельная операция «Поставка».</p>}
            {op.type === 'lost_sale' && <p className="muted">Покупатель хотел купить, но не смог. Деньги и остатки не изменились. Отказы «нет в наличии» учитываются адаптацией как неудовлетворённый спрос.</p>}
            {op.type === 'withdrawal' && <p className="muted">Деньги переместились из кассы магазина в личный кошелёк владельца. Это не расход бизнеса и не влияет на результат периода.</p>}
          </>
        )}
      </div>
    </div>
  )
}
