import { useMemo, useState } from 'react'
import { api, type Item, type StoreView } from '../api'
import type { Ctx } from '../App'
import { CATEGORIES, num, productMap, rub } from '../format'

type SortKey = 'name' | 'qty' | 'cover' | 'margin' | 'sold' | 'lost'

/** Таблица товаров магазина: остатки, цены, прогноз; заказ и продажа прямо из строки. */
export default function ProductsTable({ ctx, store }: { ctx: Ctx; store: StoreView }) {
  const { state } = ctx
  const pm = productMap(state)
  const cap = state.stage.capacity
  const [q, setQ] = useState('')
  const [cat, setCat] = useState('')
  const [onlyLow, setOnlyLow] = useState(false)
  const [sort, setSort] = useState<{ key: SortKey; dir: 1 | -1 }>({ key: 'name', dir: 1 })

  const rows = useMemo(() => {
    const ql = q.trim().toLowerCase()
    const list = store.items.filter(it => {
      const p = pm[it.product_id]
      if (ql && !p.name.toLowerCase().includes(ql)) return false
      if (cat && p.category !== cat) return false
      if (onlyLow && it.qty + it.in_transit > Math.max(it.order_forecast * 0.5, cap * 0.15)) return false
      return true
    })
    const val = (it: Item): number | string => {
      const p = pm[it.product_id]
      switch (sort.key) {
        case 'qty': return it.qty
        case 'cover': return it.order_forecast > 0 ? it.qty / it.order_forecast : 999
        case 'margin': return (it.price - it.avg_cost) / it.price
        case 'sold': return it.sold_today
        case 'lost': return it.lost_today
        default: return p.name
      }
    }
    return [...list].sort((a, b) => {
      const x = val(a), y = val(b)
      return (x < y ? -1 : x > y ? 1 : 0) * sort.dir
    })
  }, [store.items, q, cat, onlyLow, sort, pm, cap])

  const th = (key: SortKey, label: string, title?: string) => (
    <th className="sortable" title={title} onClick={() => setSort(s => ({ key, dir: s.key === key ? (-s.dir as 1 | -1) : key === 'name' ? 1 : -1 }))}>
      {label}{sort.key === key ? (sort.dir === 1 ? ' ▲' : ' ▼') : ''}
    </th>
  )

  return (
    <section className="card">
      <div className="card-head">
        <h2>📦 Товары и остатки — {store.name}</h2>
        <div className="filters">
          <input placeholder="🔍 Поиск товара" value={q} onChange={e => setQ(e.target.value)} />
          <select value={cat} onChange={e => setCat(e.target.value)}>
            <option value="">Все категории</option>
            {Object.entries(CATEGORIES).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </select>
          <label className="check"><input type="checkbox" checked={onlyLow} onChange={e => setOnlyLow(e.target.checked)} /> Заканчиваются</label>
        </div>
      </div>
      <div className="table-wrap">
        <table className="table products">
          <thead>
            <tr>
              {th('name', 'Товар')}
              {th('qty', 'Остаток', `На полке / вместимость полки на этапе «${state.stage.name}» — ${cap} шт. 🚚 — уже заказано и едет`)}
              <th title="Цена, по которой покупают у вас. Нажмите, чтобы изменить">Цена продажи</th>
              <th title="Цена поставщика за штуку">Закупка</th>
              {th('margin', 'Наценка', 'Доля прибыли в цене: (цена − средняя себестоимость) / цена')}
              {th('cover', 'Прогноз', 'Сколько продадим в день при текущей цене = желаемый спрос × доля согласных на цену. И на сколько дней хватит остатка')}
              {th('sold', 'Продано', 'Продано сегодня')}
              {th('lost', 'Упущено', 'Сегодня хотели купить, но товара не было')}
              <th>Действия</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(it => <ProductRow key={it.product_id} ctx={ctx} store={store} it={it} />)}
            {rows.length === 0 && <tr><td colSpan={9} className="empty">Ничего не найдено</td></tr>}
          </tbody>
        </table>
      </div>
      <p className="muted small">
        Заказ приезжает через {state.stage.lead_hours} рабочих часа (ночью машины не ездят). Пока он в пути, его сумма с доставкой ({rub(state.stage.delivery_fee)} за машину)
        зарезервирована: в кассе деньги ещё есть, но на новые заказы их не потратить. Оплата — при приёмке. Если денег на заказ не хватает — он не оформляется, ничего не меняется.
        Продать больше, чем есть на полке, нельзя: покупатель уходит, а система записывает «упущенный спрос».
      </p>
    </section>
  )
}

function ProductRow({ ctx, store, it }: { ctx: Ctx; store: StoreView; it: Item }) {
  const { state, act } = ctx
  const p = productMap(state)[it.product_id]
  const cap = state.stage.capacity
  const free = cap - it.qty - it.in_transit
  const suggest = Math.max(1, Math.min(free, Math.ceil(it.order_forecast * 1.5) - it.qty - it.in_transit))
  const [qty, setQty] = useState<number | ''>('')
  const orderQty = qty === '' ? suggest : qty
  const fee = state.stage.delivery_fee
  const cost = orderQty * p.buy_price + fee
  const available = store.cash - store.reserved
  const short = cost - available
  const [price, setPrice] = useState<string | null>(null)
  const pct = Math.min(100, (it.qty / cap) * 100)
  const cover = it.order_forecast > 0 ? it.qty / it.order_forecast : null
  const margin = it.price > 0 ? ((it.price - it.avg_cost) / it.price) * 100 : 0

  const commitPrice = () => {
    if (price === null) return
    const v = Math.round(parseFloat(price.replace(',', '.')) * 100)
    setPrice(null)
    if (!isNaN(v) && v !== it.price) act(api.price(store.id, it.product_id, v), { title: `Цена «${p.name}»`, storeId: store.id })
  }

  return (
    <tr className={it.qty === 0 ? 'row-empty' : ''}>
      <td className="cell-product">
        <span className="emoji">{p.emoji}</span>
        <div><b>{p.name}</b><div className="muted small">{CATEGORIES[p.category]}</div></div>
      </td>
      <td>
        <div className="stock-cell">
          <b className={it.qty === 0 ? 'bad' : ''}>{it.qty}</b><span className="muted small"> / {cap}</span>
          {it.in_transit > 0 && <span className="transit small" title="Заказано, едет к вам"> 🚚+{it.in_transit}</span>}
          <div className={`mini-bar ${pct < 15 ? 'low' : pct < 50 ? 'mid' : ''}`}><div style={{ width: `${pct}%` }} /></div>
        </div>
      </td>
      <td>
        {price === null
          ? <button className="link" onClick={() => setPrice((it.price / 100).toString())} title={`Рекомендованная: ${rub(p.base_price)}`}>
            {rub(it.price)}{it.price > p.base_price ? ' ⚠️' : ''}
          </button>
          : <input className="price-input" autoFocus value={price} onChange={e => setPrice(e.target.value)} onBlur={commitPrice}
            onKeyDown={e => { if (e.key === 'Enter') commitPrice(); if (e.key === 'Escape') setPrice(null) }} />}
      </td>
      <td className="muted">{rub(p.buy_price)}</td>
      <td className={margin < 20 ? 'bad' : ''}>{num(margin)}%</td>
      <td className="nowrap" title={`Хотят купить ≈${num(it.forecast, 1)} шт/день (план ${num(it.initial_forecast, 1)}, обучено на ${it.samples} дн.) × согласны на цену ${num(it.conversion * 100)}%${it.conversion_n ? ` (по ${it.conversion_n} шт. при этой цене)` : ' (оценка, данных при этой цене ещё нет)'}`}>
        <b>{num(it.order_forecast, 1)}</b><span className="muted small">/день</span>
        {it.conversion < 0.99 && <span className="small bad"> · цена −{num((1 - it.conversion) * 100)}%</span>}
        <div className={`small ${cover !== null && cover < 0.5 ? 'bad' : 'muted'}`}>{cover === null ? '—' : `хватит на ${num(cover, 1)} дн.`}</div>
      </td>
      <td>{it.sold_today}</td>
      <td className={it.lost_today ? 'bad' : 'muted'}>{it.lost_today}</td>
      <td>
        <div className="row-actions">
          <input type="number" min={1} max={free} className="qty-input" value={qty} placeholder={String(suggest)}
            onChange={e => setQty(e.target.value === '' ? '' : Math.max(0, +e.target.value))} title="Сколько заказать" />
          <button className="btn btn-sm btn-primary" disabled={free <= 0 || orderQty <= 0}
            title={free <= 0 ? 'Полка заполнена (с учётом того, что уже едет)' : `Заказать ${orderQty} шт: товар ${rub(orderQty * p.buy_price)} + доставка ${rub(fee)}. Приедет через ${state.stage.lead_hours} ч`}
            onClick={async () => { if (await act(api.order(store.id, it.product_id, orderQty), { title: `Заказ «${p.name}» × ${orderQty} — приедет через ${state.stage.lead_hours} ч`, storeId: store.id })) setQty('') }}>
            🚚 {rub(cost)}
          </button>
          <button className="btn btn-sm" disabled={it.qty === 0} title={it.qty === 0 ? 'Нечего продавать — полка пустая' : `Продать 1 шт за ${rub(it.price)}`}
            onClick={() => act(api.sell(store.id, it.product_id, 1), { title: `Продажа «${p.name}» × 1`, storeId: store.id })}>
            💰 Продать
          </button>
        </div>
        {short > 0 && free > 0 && <div className="warn small">Не хватает {rub(short)}{store.reserved > 0 ? ` (${rub(store.reserved)} уже в резерве под заказы)` : ''} — заказ не оформится</div>}
      </td>
    </tr>
  )
}
