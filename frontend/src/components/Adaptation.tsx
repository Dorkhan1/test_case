import { useEffect, useState } from 'react'
import { api, type AdaptConfig, type AdaptLog, type GameEvent, type StoreView } from '../api'
import type { Ctx } from '../App'
import { num, productMap, rub } from '../format'
import { MultiLine } from './Charts'

/** Адаптация спроса: параметры, выученные прогнозы, данные, которые их изменили, и сброс. */
export default function Adaptation({ ctx, store }: { ctx: Ctx; store: StoreView }) {
  const { state, act } = ctx
  const pm = productMap(state)
  const [cfg, setCfg] = useState<AdaptConfig>(state.adapt_config)
  const [product, setProduct] = useState(store.items[0]?.product_id ?? 'water')
  const [hist, setHist] = useState<AdaptLog[]>([])
  const [events, setEvents] = useState<GameEvent[]>([])
  const hasForecastRules = state.rules.some(r => r.enabled && (r.trigger_mode === 'forecast' || r.order_mode === 'forecast'))

  useEffect(() => { setCfg(state.adapt_config) }, [state.adapt_config])
  useEffect(() => { api.adaptHistory(store.id, product).then(setHist) }, [store.id, product, state.ops_count, state.adapt_config])
  useEffect(() => { api.events(0, 'adaptation,adaptation_reset,adaptation_config,adaptation_rescale', 15).then(setEvents) }, [state.ops_count, state.adapt_config, state.game.day])

  const updates = hist.filter(h => h.kind === 'update')
  const days = updates.map(h => h.day)
  const item = store.items.find(i => i.product_id === product)
  const dirty = JSON.stringify(cfg) !== JSON.stringify(state.adapt_config)
  const lead = state.stage.lead_hours / 14 // доля рабочего дня (8:00–22:00), пока едет заказ

  return (
    <div className="stack">
      <section className="card explain-card">
        <h2>🧠 Как система учится на ваших данных</h2>
        <div className="explain-grid">
          <div><b>Сигнал</b><p>За каждый закрытый день по каждому товару в каждом магазине — сколько хотели купить: <i>продано + «нет в наличии» + «дорого»</i>. Симуляция записывает каждое желание покупателя, поэтому спрос виден даже при пустой полке.</p></div>
          <div><b>Цена</b><p>Отдельно система считает <b>долю согласных на текущую цену</b> — по каждому покупателю, не дожидаясь конца дня. Сменили цену — эта доля копится заново (до данных — осторожная оценка). Заказ = спрос × доля, поэтому после подорожания правило сразу заказывает меньше, а выученный спрос не портится.</p></div>
          <div><b>Старт</b><p>Плановый прогноз из каталога (с учётом трафика этапа и района). При переезде план пересчитывается, а выученный прогноз умножается на рост потока покупателей. Реальный спрос скрыт и отличается: кофе популярнее плана, жвачка менее популярна, мороженое сезонное, в районах свои вкусы.</p></div>
          <div><b>Правило изменения</b><p><code>прогноз = α × факт + (1 − α) × прогноз</code>, α = {state.adapt_config.alpha}. Чем больше α, тем быстрее прогноз реагирует и тем сильнее скачет.</p></div>
          <div><b>На что влияет</b><p>На правила «по прогнозу»: заказать, когда на полке + в пути меньше, чем продастся за доставку ({state.stage.lead_hours} ч) + {state.adapt_config.safety_days} дн.; заказать до уровня «доставка + {state.adapt_config.cover_days} дн.». Ошибка прогноза — это пустые полки или лишние машины по {rub(state.stage.delivery_fee)}. Проведённые операции не меняются: прогноз записан в каждой автопоставке.</p></div>
        </div>
        {!hasForecastRules && <p className="warn small">Сейчас нет включённых правил «по прогнозу», поэтому прогноз только копится. Создайте такое правило во вкладке «Автоматизация», и заказы начнут подстраиваться под спрос.</p>}
      </section>

      <div className="grid-2">
        <section className="card">
          <h2>⚙️ Параметры адаптации</h2>
          <div className="rule-form">
            <label>α — скорость обучения ({cfg.alpha.toFixed(2)})
              <input type="range" min={0.05} max={1} step={0.05} value={cfg.alpha} onChange={e => setCfg(c => ({ ...c, alpha: +e.target.value }))} />
            </label>
            <label>Заказ на сколько дней спроса ({cfg.cover_days} дн.)
              <input type="range" min={0.5} max={5} step={0.5} value={cfg.cover_days} onChange={e => setCfg(c => ({ ...c, cover_days: +e.target.value }))} />
            </label>
            <label>Страховой запас ({cfg.safety_days} дн.)
              <input type="range" min={0} max={Math.min(2, cfg.cover_days)} step={0.1} value={cfg.safety_days} onChange={e => setCfg(c => ({ ...c, safety_days: +e.target.value }))} />
            </label>
            <label className="check"><input type="checkbox" checked={cfg.enabled} onChange={e => setCfg(c => ({ ...c, enabled: e.target.checked }))} /> Обучение включено (если выключить, прогноз замораживается)</label>
          </div>
          <div className="row wrap">
            <button className="btn btn-primary" disabled={!dirty} onClick={() => act(api.adaptConfig(cfg), { title: 'Параметры адаптации сохранены', silent: true })}>Сохранить параметры</button>
            <button className="btn btn-warn" onClick={() => { if (confirm('Вернуть все прогнозы к плановым значениям? Журнал операций не изменится.')) act(api.adaptReset(false), { title: 'Адаптация сброшена' }) }}>↺ Сбросить выученное</button>
            <button className="btn btn-ghost" onClick={() => { if (confirm('Сбросить прогнозы и вернуть параметры по умолчанию?')) act(api.adaptReset(true), { title: 'Адаптация сброшена полностью' }) }}>↺ Сбросить всё</button>
          </div>
          <p className="muted small">Параметры и выученные прогнозы хранятся в SQLite (таблицы <code>adaptation_config</code>, <code>adaptation</code>) и переживают перезапуск. Каждое изменение записано в <code>adaptation_log</code>.</p>
        </section>

        <section className="card">
          <div className="card-head">
            <h2>📉 Факт и прогноз</h2>
            <select value={product} onChange={e => setProduct(e.target.value)}>
              {store.items.map(i => <option key={i.product_id} value={i.product_id}>{pm[i.product_id].emoji} {pm[i.product_id].name}</option>)}
            </select>
          </div>
          <MultiLine days={days}
            series={[
              { name: 'Хотели купить', cls: 'obs', values: updates.map(h => h.observed) },
              { name: 'Прогноз', cls: 'fc', values: updates.map(h => h.new) },
              { name: 'План', cls: 'plan', values: updates.map(() => item?.initial_forecast ?? null), dashed: true },
            ]}
            marks={hist.filter(h => h.kind === 'reset' || h.kind === 'rescale').map(h => ({ day: h.day, label: h.kind === 'reset' ? 'сброс' : `переезд ×${num(h.new / (h.old || 1), 1)}` }))} />
          {item && <p className="small">Сейчас: план <b>{num(item.initial_forecast, 1)}</b> → прогноз <b>{num(item.forecast, 1)}</b> шт/день, обучено на {item.samples} дн.
            {updates.length > 0 && <> Последний день: продано {num(updates[updates.length - 1].sold)}, не хватило на полке {num(updates[updates.length - 1].lost)}, отказались из-за цены {num(updates[updates.length - 1].lost_price)}.</>}
            {' '}Согласны на цену {rub(item.price)}: <b>{num(item.conversion * 100)}%</b>{item.conversion_n ? ` (по ${item.conversion_n} шт.)` : ' (оценка)'} → ожидаем продавать <b>{num(item.order_forecast, 1)}</b> шт/день.</p>}
        </section>
      </div>

      <section className="card">
        <h2>📋 Выученные прогнозы — {store.name}</h2>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>Товар</th><th className="num">План</th><th className="num">Хотят купить</th><th className="num">Отличие</th><th className="num">Согласны на цену</th><th className="num">Продадим</th><th className="num">Факт вчера</th><th className="num">Дней данных</th><th className="num">Порог правила «по прогнозу»</th><th className="num">Заказ до</th></tr></thead>
            <tbody>
              {store.items.map(i => {
                const d = i.initial_forecast > 0 ? (i.forecast / i.initial_forecast - 1) * 100 : 0
                const last = i.samples > 0
                return (
                  <tr key={i.product_id} className={i.product_id === product ? 'hl' : 'clickable'} onClick={() => setProduct(i.product_id)}>
                    <td>{pm[i.product_id].emoji} {pm[i.product_id].name}</td>
                    <td className="num muted">{num(i.initial_forecast, 1)}</td>
                    <td className="num">{num(i.forecast, 1)}</td>
                    <td className={`num ${Math.abs(d) > 20 ? (d > 0 ? 'good' : 'bad') : 'muted'}`}>{d > 0 ? '+' : ''}{num(d)}%</td>
                    <td className={`num ${i.conversion < 0.9 ? 'bad' : 'muted'}`} title={i.conversion_n ? `по ${i.conversion_n} шт. при цене ${rub(i.price)}` : 'оценка: при этой цене данных ещё нет'}>{num(i.conversion * 100)}%{i.conversion_n ? '' : '*'}</td>
                    <td className="num"><b>{num(i.order_forecast, 1)}</b></td>
                    <td className="num">{last ? num(i.last_observed) : '—'}</td>
                    <td className="num">{i.samples}</td>
                    <td className="num">{Math.ceil(i.order_forecast * (lead + state.adapt_config.safety_days))}</td>
                    <td className="num">{Math.min(state.stage.capacity, Math.ceil(i.order_forecast * (lead + state.adapt_config.cover_days)))}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      </section>

      <section className="card">
        <h2>🗒 Что изменило поведение системы</h2>
        {events.length === 0 ? <p className="muted">Изменений пока нет — закройте хотя бы один день.</p> : (
          <ul className="feed-list">
            {events.map(e => <li key={e.id}><span className="muted small">День {e.day}</span> {e.text}</li>)}
          </ul>
        )}
      </section>
    </div>
  )
}
