import { useEffect, useState } from 'react'
import type { GameState, Product, StoreView, Visit } from '../api'
import { rub } from '../format'

const AVATARS = ['🧑', '👩', '👨', '🧓', '👧', '👦', '👩‍🦰', '👨‍🦱', '🧔', '👵', '👱‍♀️', '🧑‍🦱']
const WALK_MS = 3200

interface Actor { key: string; visit: Visit; delay: number }

/**
 * Сцена магазина. Покупатели из ответа сервера (visits) идут к прилавку
 * равномерно в течение игрового часа: зелёный пузырь — купил, красный — не нашёл товар.
 * Грузовик — автозаказ по правилу. Полки показывают остаток относительно вместимости.
 */
export default function Scene({ state, store, visits, products }: {
  state: GameState; store: StoreView; products: Record<string, Product>
  visits: { batch: number; items: Visit[]; duration: number }
}) {
  const [actors, setActors] = useState<Actor[]>([])

  useEffect(() => {
    if (!visits.batch) return
    const mine = visits.items.filter(v => v.store_id === store.id).slice(0, 40)
    const span = Math.max(visits.duration - 600, 500)
    const next = mine.map((v, i) => ({ key: `${visits.batch}-${i}`, visit: v, delay: (i / Math.max(mine.length, 1)) * span }))
    setActors(a => [...a, ...next].slice(-60))
    const t = setTimeout(() => {
      setActors(a => a.filter(x => !next.some(n => n.key === x.key)))
    }, span + WALK_MS + 500)
    return () => clearTimeout(t)
  }, [visits, store.id])

  const cap = state.stage.capacity
  const stage = state.game.stage
  const hour = state.game.hour
  const sunPos = ((hour - 8) / 14) * 100
  const locked = state.next_stage ? state.products.filter(p => p.stage === state.game.stage + 1) : []
  const soldToday = store.items.reduce((s, i) => s + i.sold_today, 0)
  const lostToday = store.items.reduce((s, i) => s + i.lost_today, 0)

  return (
    <section className={`scene card stage-${stage} loc-${store.location} ${hour >= 19 ? 'dusk' : ''}`}>
      <div className="sky">
        <div className="sun" style={{ left: `${sunPos}%`, bottom: `${20 + Math.sin((sunPos / 100) * Math.PI) * 55}%` }}>{hour >= 19 ? '🌙' : '☀️'}</div>
        <div className="cloud c1">☁️</div><div className="cloud c2">☁️</div>
        <div className="skyline">{store.location === 'office' ? '🏢🏢🏙️🏢' : store.location === 'station' ? '🚉🚆🏢' : store.location === 'suburb' ? '🏘️🌳🏘️🌳' : '🌳🚏🌳🏠'}</div>
      </div>

      <div className="shopfront">
        <div className="sign">
          <span>{stage === 1 ? '🛖' : stage === 2 ? '🏪' : '🏬'}</span> {store.name}
          <small>{store.location_name}</small>
        </div>
        <div className="awning" />
        <div className="interior">
          <div className="shelves">
            {store.items.map(it => {
              const p = products[it.product_id]
              const pct = Math.min(100, (it.qty / cap) * 100)
              const level = it.qty === 0 ? 'empty' : pct < 15 ? 'low' : pct < 50 ? 'mid' : 'ok'
              return (
                <div key={it.product_id} className={`shelf-item ${level}`} title={`${p.name}: ${it.qty} из ${cap} шт`}>
                  <div className="shelf-emoji">{p.emoji}</div>
                  <div className="shelf-bar"><div style={{ width: `${pct}%` }} /></div>
                  <div className="shelf-qty">{it.qty === 0 ? 'пусто' : it.qty}</div>
                </div>
              )
            })}
            {locked.map(p => (
              <div key={p.id} className="shelf-item locked" title={`${p.name} — откроется на этапе «${state.next_stage?.name}»`}>
                <div className="shelf-emoji">{p.emoji}</div>
                <div className="shelf-qty">🔒</div>
              </div>
            ))}
          </div>
          <div className="counter">
            <span className="cashier">{stage === 1 ? '🙂' : '🧑‍💼'}</span>
            <span className="register">🧾</span>
          </div>
        </div>
      </div>

      <div className="street">
        {actors.map(a => <ActorView key={a.key} actor={a} products={products} />)}
      </div>

      <div className="scene-stats">
        <span>🛒 Продано сегодня: <b>{soldToday}</b> шт</span>
        <span className={lostToday ? 'bad' : ''}>😞 Не нашли товар: <b>{lostToday}</b> шт</span>
        <span>💰 Выручка: <b>{rub(store.revenue_today)}</b></span>
      </div>
    </section>
  )
}

function ActorView({ actor, products }: { actor: Actor; products: Record<string, Product> }) {
  const v = actor.visit
  const style = { animationDelay: `${actor.delay}ms`, animationDuration: `${WALK_MS}ms` }
  if (v.kind === 'delivery') {
    const line = v.bought?.[0]
    return (
      <div className="actor truck" style={style}>
        <div className="bubble delivery" style={style}>+{line?.qty} {line && products[line.product_id]?.emoji} <small>{v.rule_id ? `правило #${v.rule_id}` : 'ваш заказ'}</small></div>
        <span>🚚</span>
      </div>
    )
  }
  const bought = v.bought ?? []
  const missedStock = (v.missed ?? []).filter(m => m.reason === 'нет в наличии')
  const tooExpensive = (v.missed ?? []).filter(m => m.reason === 'дорого')
  const happy = bought.length > 0 && missedStock.length === 0
  return (
    <div className="actor walker" style={style}>
      <div className={`bubble ${happy ? 'ok' : bought.length ? 'mixed' : 'bad'}`} style={style}>
        {bought.length > 0 && <span>{bought.map(b => products[b.product_id]?.emoji).join('')} +{rub(v.amount)}</span>}
        {missedStock.length > 0 && <span className="miss">нет {missedStock.map(m => products[m.product_id]?.emoji).join('')}</span>}
        {tooExpensive.length > 0 && <span className="miss">дорого {tooExpensive.map(m => products[m.product_id]?.emoji).join('')}</span>}
      </div>
      <span className="person">{AVATARS[v.avatar % AVATARS.length]}</span>
      {bought.length > 0 && <span className="bag">🛍️</span>}
    </div>
  )
}
