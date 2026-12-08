import { useState } from 'react'
import type { GameEvent, Product } from '../api'

const ICONS: Record<string, string> = {
  start: '🎬', rule_fired: '🤖', rule_failed: '⛔', rule_created: '➕', rule_updated: '✏️', rule_deleted: '🗑',
  stage_up: '🚀', branch_opened: '🏬', adaptation: '🧠', adaptation_reset: '↺', adaptation_config: '⚙️', adaptation_rescale: '📐',
  cash_gap: '⚠️', generated: '⚡', delivery_arrived: '🚚', delivery_rejected: '🚫',
}

const FILTERS: { id: string; label: string; kinds: string[] | null }[] = [
  { id: 'all', label: 'Всё', kinds: null },
  { id: 'rules', label: '🤖 Правила', kinds: ['rule_fired', 'rule_failed', 'rule_created', 'rule_updated', 'rule_deleted'] },
  { id: 'supply', label: '🚚 Поставки', kinds: ['delivery_arrived', 'delivery_rejected', 'rule_fired', 'rule_failed'] },
  { id: 'adapt', label: '🧠 Адаптация', kinds: ['adaptation', 'adaptation_reset', 'adaptation_config', 'adaptation_rescale'] },
  { id: 'biz', label: '🚀 Бизнес', kinds: ['stage_up', 'branch_opened', 'cash_gap', 'generated', 'start'] },
]

/** Лента событий: когда сработала автоматизация и что она изменила, переходы, адаптация. */
export default function EventFeed({ events, openOp }: { events: GameEvent[]; products: Record<string, Product>; openOp: (id: number) => void }) {
  const [filter, setFilter] = useState('all')
  const kinds = FILTERS.find(f => f.id === filter)?.kinds
  const list = kinds ? events.filter(e => kinds.includes(e.kind)) : events
  return (
    <section className="card feed">
      <h3>📣 События</h3>
      <div className="chips">
        {FILTERS.map(f => <button key={f.id} className={`chip ${filter === f.id ? 'active' : ''}`} onClick={() => setFilter(f.id)}>{f.label}</button>)}
      </div>
      <ul className="feed-list">
        {list.slice(0, 80).map(e => (
          <li key={e.id} className={`ev ev-${e.kind} ${e.op_id ? 'clickable' : ''}`} onClick={() => e.op_id && openOp(e.op_id)}
            title={e.op_id ? `Открыть операцию #${e.op_id}` : undefined}>
            <span className="ev-icon">{ICONS[e.kind] ?? '•'}</span>
            <div>
              <div className="muted tiny">День {e.day}, {String(e.hour).padStart(2, '0')}:00{e.op_id ? ` · операция #${e.op_id}` : ''}</div>
              <div className="ev-text">{e.text}</div>
            </div>
          </li>
        ))}
        {list.length === 0 && <li className="muted small">Пока пусто</li>}
      </ul>
    </section>
  )
}
