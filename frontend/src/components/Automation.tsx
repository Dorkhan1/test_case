import { useEffect, useState } from 'react'
import { api, type Rule, type RuleInput, type RulePreview } from '../api'
import type { Ctx } from '../App'
import { productMap, rub } from '../format'
import OperationsTable from './OperationsTable'

const DEFAULT: RuleInput = { store_id: null, product_id: null, trigger_mode: 'fixed', threshold: 5, order_mode: 'upto', qty: 30, on_insufficient: 'skip' }

/** Правила автозаказа: конструктор с предпросмотром, список правил, журнал срабатываний. */
export default function Automation({ ctx }: { ctx: Ctx }) {
  const { state, act } = ctx
  const [editing, setEditing] = useState<number | null>(null)
  const [form, setForm] = useState<RuleInput>({ ...DEFAULT })
  const [preview, setPreview] = useState<RulePreview[] | null>(null)
  const [previewErr, setPreviewErr] = useState('')
  const pm = productMap(state)
  const max = state.stage.max_rules
  const cfg = state.adapt_config

  useEffect(() => {
    const t = setTimeout(() => {
      api.previewRule(form).then(p => { setPreview(p); setPreviewErr('') }).catch(e => { setPreview(null); setPreviewErr(e.message) })
    }, 200)
    return () => clearTimeout(t)
  }, [form, state.ops_count])

  const set = <K extends keyof RuleInput>(k: K, v: RuleInput[K]) => setForm(f => ({ ...f, [k]: v }))
  const save = async () => {
    const ok = editing
      ? await act(api.updateRule(editing, form), { title: `Правило #${editing} изменено` })
      : await act(api.createRule(form), { title: 'Правило создано' })
    if (ok) { setEditing(null); setForm({ ...DEFAULT }) }
  }
  const edit = (r: Rule) => {
    setEditing(r.id)
    setForm({ store_id: r.store_id, product_id: r.product_id, trigger_mode: r.trigger_mode, threshold: r.threshold, order_mode: r.order_mode, qty: r.qty, on_insufficient: r.on_insufficient })
  }
  const firing = preview?.filter(p => p.fire) ?? []

  return (
    <div className="stack">
      <div className="grid-2">
        <section className="card">
          <h2>🤖 {editing ? `Правило #${editing}` : 'Новое правило автозаказа'}</h2>
          <p className="muted small">Правило проверяется в начале каждого часа и после каждой продажи. Срабатывание — это обычная поставка в журнале с пометкой «Правило #N».</p>
          <div className="rule-form">
            {state.stores.length > 1 && (
              <label>Магазин
                <select value={form.store_id ?? ''} onChange={e => set('store_id', e.target.value ? +e.target.value : null)}>
                  <option value="">Все магазины сети</option>
                  {state.stores.map(s => <option key={s.id} value={s.id}>{s.name}</option>)}
                </select>
              </label>
            )}
            <label>Товар
              <select value={form.product_id ?? ''} onChange={e => set('product_id', e.target.value || null)}>
                <option value="">Любой товар</option>
                {state.products.filter(p => p.stage <= state.game.stage).map(p => <option key={p.id} value={p.id}>{p.emoji} {p.name}</option>)}
              </select>
            </label>
            <label>Когда
              <select value={form.trigger_mode} onChange={e => set('trigger_mode', e.target.value)}>
                <option value="fixed">На полке + в пути ≤ порога</option>
                <option value="forecast">На полке + в пути &lt; прогноз × ({state.stage.lead_hours} ч доставки + {cfg.safety_days} дн. запаса) (адаптивно)</option>
              </select>
            </label>
            {form.trigger_mode === 'fixed' && (
              <label>Порог, шт<input type="number" min={0} value={form.threshold} onChange={e => set('threshold', +e.target.value)} /></label>
            )}
            <label>Сколько заказать
              <select value={form.order_mode} onChange={e => set('order_mode', e.target.value)}>
                <option value="upto">Дозаказать до уровня</option>
                <option value="fixed">Фиксированное количество</option>
                <option value="forecast">По прогнозу: на время доставки + {cfg.cover_days} дн. спроса (адаптивно)</option>
              </select>
            </label>
            {form.order_mode !== 'forecast' && (
              <label>{form.order_mode === 'upto' ? 'Уровень, шт' : 'Количество, шт'}<input type="number" min={1} value={form.qty} onChange={e => set('qty', +e.target.value)} /></label>
            )}
            <label>Если денег не хватает
              <select value={form.on_insufficient} onChange={e => set('on_insufficient', e.target.value)}>
                <option value="skip">Пропустить и записать отказ</option>
                <option value="partial">Заказать столько, на сколько хватает</option>
              </select>
            </label>
          </div>
          <div className="row">
            <button className="btn btn-primary" onClick={save} disabled={!editing && state.rules.length >= max}>
              {editing ? 'Сохранить' : 'Создать правило'}
            </button>
            {editing && <button className="btn btn-ghost" onClick={() => { setEditing(null); setForm({ ...DEFAULT }) }}>Отмена</button>}
            <span className="muted small">Правил: {state.rules.length} из {max} на этапе «{state.stage.name}»</span>
          </div>
          <p className="muted small">Заказ едет {state.stage.lead_hours} рабочих часа, каждая машина стоит {rub(state.stage.delivery_fee)}. Поэтому заказывать надо заранее, а мелкие частые заказы съедают прибыль.
            Правило не тратит деньги, отложенные на аренду и зарплату дня, и не заказывает повторно, пока товар едет.</p>
        </section>

        <section className="card">
          <h2>👁 Что сделает правило прямо сейчас</h2>
          {previewErr && <p className="warn">{previewErr}</p>}
          {preview && (
            <>
              <p className="small">{firing.length ? <>Сработает для <b>{firing.length}</b> товаров сразу после сохранения:</> : 'Сейчас ни один товар не ниже порога — правило подождёт.'}</p>
              <div className="table-wrap short">
                <table className="table compact">
                  <thead><tr>{state.stores.length > 1 && <th>Магазин</th>}<th>Товар</th><th className="num">Остаток</th><th className="num">В пути</th><th className="num">Порог</th><th className="num">Прогноз/день</th><th className="num">Закажет</th></tr></thead>
                  <tbody>
                    {preview.map(p => (
                      <tr key={`${p.store_id}-${p.product_id}`} className={p.fire ? 'hl' : ''}>
                        {state.stores.length > 1 && <td className="small">{state.stores.find(s => s.id === p.store_id)?.name}</td>}
                        <td>{pm[p.product_id].emoji} {pm[p.product_id].name}</td>
                        <td className="num">{p.stock}</td><td className="num">{p.in_transit || '—'}</td><td className="num">{p.threshold}</td><td className="num">{p.forecast.toFixed(1)}</td>
                        <td className="num">{p.fire ? <b>+{p.qty}</b> : '—'}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
        </section>
      </div>

      <section className="card">
        <h2>📋 Правила</h2>
        {state.rules.length === 0 ? <p className="muted">Правил пока нет. Без них товар придётся заказывать вручную.</p> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>#</th><th>Правило</th><th>Магазин</th><th className="num">Сработало</th><th className="num">Отказов</th><th>Вкл.</th><th></th></tr></thead>
              <tbody>
                {state.rules.map(r => (
                  <tr key={r.id} className={r.enabled ? '' : 'disabled'}>
                    <td>{r.id}</td>
                    <td>{r.description}</td>
                    <td className="small">{r.store_id ? state.stores.find(s => s.id === r.store_id)?.name : 'Все'}</td>
                    <td className="num"><b>{r.fired}</b></td>
                    <td className={`num ${r.failed ? 'bad' : ''}`}>{r.failed}</td>
                    <td><input type="checkbox" checked={r.enabled} onChange={e => act(api.updateRule(r.id, { ...r, enabled: e.target.checked }), { title: `Правило #${r.id} ${e.target.checked ? 'включено' : 'выключено'}`, silent: false })} /></td>
                    <td className="nowrap">
                      <button className="btn btn-sm" onClick={() => edit(r)}>✏️</button>
                      <button className="btn btn-sm btn-ghost" onClick={() => { if (confirm(`Удалить правило #${r.id}? Проведённые им операции останутся в журнале.`)) act(api.deleteRule(r.id), { title: 'Правило удалено' }) }}>🗑</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <OperationsTable ctx={ctx} preset={{ source: 'rule' }} compact title="⚡ Последние срабатывания и отказы правил" />
    </div>
  )
}
