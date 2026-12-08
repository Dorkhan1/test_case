import { useState } from 'react'
import { api } from '../api'
import type { Ctx } from '../App'
import { num, rub } from '../format'

/** Развитие: этапы, условия перехода с прогрессом, новые возможности, открытие филиалов. */
export default function Growth({ ctx }: { ctx: Ctx }) {
  const { state, act } = ctx
  const cur = state.game.stage
  const freeLocs = state.locations.filter(l => l.id !== 'stop' && !state.stores.some(s => s.location === l.id))
  const [loc, setLoc] = useState(freeLocs[0]?.id ?? '')
  const [name, setName] = useState('')
  const [from, setFrom] = useState(state.stores[0].id)
  const allOk = state.requirements.every(r => r.ok)
  const location = state.locations.find(l => l.id === loc)

  return (
    <div className="stack">
      <section className="card">
        <h2>🚀 Путь бизнеса</h2>
        <div className="stages">
          {state.stages.map(s => (
            <div key={s.level} className={`stage-card ${s.level === cur ? 'current' : s.level < cur ? 'done' : 'future'}`}>
              <div className="stage-icon">{s.level === 1 ? '🛖' : s.level === 2 ? '🏪' : '🏬'}</div>
              <h3>{s.level}. {s.name} {s.level < cur && '✓'}{s.level === cur && <span className="badge-now">сейчас</span>}</h3>
              <ul className="small">{s.unlocks.map(u => <li key={u}>{u}</li>)}</ul>
              <div className="stage-params small">
                <span>👥 ~{num(s.traffic)} покупателей/день на точку</span>
                <span>📦 полка {s.capacity} шт</span>
                <span>🚚 заказ едет {s.lead_hours} ч · доставка {rub(s.delivery_fee)}</span>
                <span>🧾 аренда {rub(s.rent)}{s.salary ? ` + зарплата ${rub(s.salary)}` : ''} в день</span>
                {s.upgrade_cost > 0 && <span>🏗️ переход: {rub(s.upgrade_cost)}{s.branch_capital ? ` + ${rub(s.branch_capital)} капитал филиала` : ''}</span>}
              </div>
            </div>
          ))}
        </div>
      </section>

      <section className="card">
        <h2>{cur < 3 ? `🎯 Условия перехода: ${state.stage.name} → ${state.next_stage?.name}` : '🎯 Новый филиал'}</h2>
        <div className="reqs">
          {state.requirements.map(r => {
            const pct = Math.max(0, Math.min(100, r.target ? (r.current / r.target) * 100 : 100))
            return (
              <div key={r.label} className={`req ${r.ok ? 'ok' : ''}`}>
                <div className="req-head"><span>{r.ok ? '✅' : '⏳'} {r.label}</span>
                  <b>{r.money ? rub(r.current) : num(r.current)} / {r.money ? rub(r.target) : num(r.target)}</b></div>
                <div className="progress"><div style={{ width: `${pct}%` }} /></div>
              </div>
            )
          })}
        </div>

        {cur === 1 && (
          <>
            <p className="small">Переезд стоит {rub(state.next_stage!.upgrade_cost)} — это инвестиция: деньги уходят из кассы, но в результат периода не входят. Зачем: втрое больше покупателей и 5 новых товаров, но аренда и зарплата растут до {rub(state.next_stage!.rent + state.next_stage!.salary)} в день. Пустые полки в магазине обходятся дороже — нужна автоматизация.</p>
            <button className="btn btn-primary big" disabled={!allOk} onClick={() => act(api.upgrade('', ''), { title: 'Переезд в магазин' })}>🏪 Переехать в магазин</button>
          </>
        )}

        {cur >= 2 && (
          <div className="branch-form">
            <p className="small">
              {cur === 2
                ? <>Переход в сеть = открытие первого филиала: {rub(state.next_stage!.upgrade_cost)} на открытие (инвестиция) + {rub(state.next_stage!.branch_capital)} стартового капитала переводом в кассу филиала. В каждом районе свой спрос: адаптация будет учиться отдельно для каждой точки.</>
                : <>Каждый филиал: {rub(state.stage.upgrade_cost)} на открытие + {rub(state.stage.branch_capital)} стартового капитала из кассы выбранной точки.</>}
            </p>
            {freeLocs.length === 0 ? <p className="muted">Все районы заняты — сеть построена 🎉</p> : (
              <div className="row wrap">
                {cur >= 3 && (
                  <label>Деньги из
                    <select value={from} onChange={e => setFrom(+e.target.value)}>
                      {state.stores.map(s => <option key={s.id} value={s.id}>{s.name} ({rub(s.cash)})</option>)}
                    </select>
                  </label>
                )}
                <label>Район
                  <select value={loc} onChange={e => setLoc(e.target.value)}>
                    {freeLocs.map(l => <option key={l.id} value={l.id}>{l.name} — трафик ×{l.traffic}</option>)}
                  </select>
                </label>
                <label>Название
                  <input placeholder={location ? `Магазин: ${location.name}` : ''} value={name} onChange={e => setName(e.target.value)} />
                </label>
                <button className="btn btn-primary big" disabled={!allOk || !loc}
                  onClick={async () => {
                    const p = cur === 2 ? api.upgrade(name, loc) : api.openBranch(from, name, loc)
                    if (await act(p, { title: cur === 2 ? 'Создание сети' : 'Новый филиал' })) setName('')
                  }}>
                  🏬 {cur === 2 ? 'Стать сетью и открыть филиал' : 'Открыть филиал'}
                </button>
              </div>
            )}
            {location && <p className="muted small">📍 {location.name}: {location.hint}</p>}
          </div>
        )}
      </section>
    </div>
  )
}
