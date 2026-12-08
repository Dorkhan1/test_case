import { useEffect, useState } from 'react'
import { api, type Check, type DayStat, type PnL, type StoreView } from '../api'
import type { Ctx } from '../App'
import { rub } from '../format'
import { BarLineChart } from './Charts'

/** Финансы: результат за период, движение денег, деньги владельца, сверка итогов с журналом. */
export default function Finance({ ctx, store }: { ctx: Ctx; store: StoreView }) {
  const { state } = ctx
  const day = state.game.day
  const [scope, setScope] = useState<string>('')
  const [range, setRange] = useState<{ from: number; to: number }>({ from: 1, to: day })
  const [preset, setPreset] = useState('all')
  const [pnl, setPnl] = useState<PnL | null>(null)
  const [checks, setChecks] = useState<Check[] | null>(null)
  const [checking, setChecking] = useState(false)
  const [daily, setDaily] = useState<DayStat[]>([])
  const scopeId = scope ? +scope : null

  useEffect(() => {
    const r = preset === 'today' ? { from: day, to: day } : preset === 'yesterday' ? { from: day - 1, to: day - 1 }
      : preset === '7' ? { from: Math.max(1, day - 7), to: day - 1 } : preset === 'all' ? { from: 1, to: day } : null
    if (r) setRange(r)
  }, [preset, day])

  useEffect(() => { api.report(scopeId, range.from, range.to).then(setPnl) }, [scopeId, range, state.ops_count])
  useEffect(() => { api.daily(scopeId).then(setDaily) }, [scopeId, state.ops_count])

  const reconcile = async () => {
    setChecking(true)
    try { setChecks(await api.reconcile()) } finally { setChecking(false) }
  }
  useEffect(() => { setChecks(null) }, [state.ops_count])

  return (
    <div className="grid-2">
      <section className="card">
        <div className="card-head">
          <h2>📊 Результат за период</h2>
          <div className="filters">
            {state.stores.length > 1 && (
              <select value={scope} onChange={e => setScope(e.target.value)}>
                <option value="">Вся сеть</option>
                {state.stores.map(s => <option key={s.id} value={s.id}>{s.name}</option>)}
              </select>
            )}
            <select value={preset} onChange={e => setPreset(e.target.value)}>
              <option value="today">Сегодня (день {day})</option>
              <option value="yesterday">Вчера</option>
              <option value="7">Последние 7 полных дней</option>
              <option value="all">Всё время</option>
              <option value="custom">Свой период…</option>
            </select>
            {preset === 'custom' && (
              <>
                <input type="number" className="day-input" min={1} value={range.from} onChange={e => setRange(r => ({ ...r, from: +e.target.value }))} />
                <input type="number" className="day-input" min={1} value={range.to} onChange={e => setRange(r => ({ ...r, to: +e.target.value }))} />
              </>
            )}
          </div>
        </div>
        {pnl && (
          <>
            <div className="muted small">Дни {pnl.day_from}–{pnl.day_to} · {pnl.ops_count.toLocaleString('ru')} операций · {pnl.sales_count.toLocaleString('ru')} чеков</div>
            <table className="pnl">
              <tbody>
                <tr><td>Выручка от продаж</td><td className="num">{rub(pnl.revenue)}</td></tr>
                <tr className="minus"><td>− Себестоимость проданного <Hint t="Закупочная цена именно тех единиц, что проданы (средневзвешенная)" /></td><td className="num">{rub(pnl.cogs)}</td></tr>
                <tr className="sub"><td>= Валовая прибыль</td><td className="num">{rub(pnl.gross_profit)}</td></tr>
                <tr className="minus"><td>− Аренда</td><td className="num">{rub(pnl.rent)}</td></tr>
                <tr className="minus"><td>− Зарплата продавцов</td><td className="num">{rub(pnl.salary)}</td></tr>
                <tr className="minus"><td>− Доставка заказов <Hint t="Плата поставщику за каждую машину. Мелкие частые заказы — много доставок" /></td><td className="num">{rub(pnl.delivery_fees)}</td></tr>
                <tr className={`total ${pnl.result < 0 ? 'bad' : 'good'}`}><td>= Результат периода</td><td className="num">{rub(pnl.result)}</td></tr>
              </tbody>
            </table>
            <details className="explain" open>
              <summary>Что входит в результат и что нет</summary>
              <ul className="small">
                <li><b>Входит:</b> выручка, себестоимость проданного товара, аренда, зарплата и плата за доставку — то, что зарабатывает и тратит бизнес.</li>
                <li><b>Закупки не входят сразу:</b> оплаченный товар лежит на полке как запас. В расход он попадает, когда продан (себестоимость).</li>
                <li><b>Не входят:</b> деньги, которые забрал владелец, и его вложения — это не доход и не расход бизнеса. Инвестиции в переезд и филиалы и переводы между точками тоже не входят.</li>
                <li>Упущенный спрос ({pnl.lost_count} отказов на {rub(pnl.lost_amount)}) — это несостоявшиеся продажи, в результат не входит.</li>
              </ul>
            </details>
            <h3>💸 Движение денег в кассе</h3>
            <table className="pnl">
              <tbody>
                <tr className="sub"><td>Касса на начало периода</td><td className="num">{rub(pnl.cash_start)}</td></tr>
                <tr><td>+ Выручка</td><td className="num">{rub(pnl.revenue)}</td></tr>
                <tr className="minus"><td>− Оплата поставок (закупки)</td><td className="num">{rub(pnl.purchases)}</td></tr>
                <tr className="minus"><td>− Аренда и зарплата</td><td className="num">{rub(pnl.opex)}</td></tr>
                {pnl.investments > 0 && <tr className="minus"><td>− Инвестиции (переезд, филиалы)</td><td className="num">{rub(pnl.investments)}</td></tr>}
                <tr className="minus owner-row"><td>− Забрал владелец 👛</td><td className="num">{rub(pnl.withdrawals)}</td></tr>
                {pnl.deposits > 0 && <tr className="owner-row"><td>+ Вложил владелец</td><td className="num">{rub(pnl.deposits)}</td></tr>}
                {(pnl.transfers_in > 0 || pnl.transfers_out > 0) && <tr><td>± Переводы между точками</td><td className="num">{rub(pnl.transfers_in - pnl.transfers_out, { sign: true })}</td></tr>}
                <tr className="total"><td>= Касса на конец периода</td><td className="num">{rub(pnl.cash_end)}</td></tr>
              </tbody>
            </table>
            {(() => {
              const calc = pnl.cash_start + pnl.revenue - pnl.purchases - pnl.opex - pnl.investments - pnl.withdrawals + pnl.deposits + pnl.transfers_in - pnl.transfers_out
              return <div className={`recon-line ${calc === pnl.cash_end ? 'ok' : 'bad'}`}>{calc === pnl.cash_end ? '✓' : '✗'} Сумма строк = {rub(calc)}, касса по журналу = {rub(pnl.cash_end)}</div>
            })()}
          </>
        )}
      </section>

      <div className="stack">
        <OwnerPanel ctx={ctx} store={store} />
        {state.game.stage >= 3 && <TransferPanel ctx={ctx} />}
        <section className="card">
          <div className="card-head">
            <h2>✅ Сверка итогов с журналом</h2>
            <button className="btn btn-primary" onClick={reconcile} disabled={checking}>{checking ? 'Проверяю…' : 'Сверить'}</button>
          </div>
          <p className="muted small">Всё пересчитывается из журнала операций SQL-запросами и сравнивается с текущими деньгами и остатками.</p>
          {checks && (
            <>
              <div className={`recon-summary ${checks.every(c => c.ok) ? 'ok' : 'bad'}`}>
                {checks.every(c => c.ok) ? `✓ Все ${checks.length} проверок сошлись` : `✗ Расхождений: ${checks.filter(c => !c.ok).length}`}
              </div>
              <ul className="checks">
                {checks.map((c, i) => (
                  <li key={i} className={c.ok ? 'ok' : 'bad'}>
                    <span className="mark">{c.ok ? '✓' : '✗'}</span>
                    <div>
                      <b>{c.name}</b>
                      <div className="muted small">{c.explain}</div>
                      <div className="small">по журналу: <b>{c.expected}</b> · фактически: <b>{c.actual}</b></div>
                    </div>
                  </li>
                ))}
              </ul>
            </>
          )}
        </section>
        <section className="card">
          <h2>📈 По дням</h2>
          <BarLineChart data={daily.slice(-30)} />
        </section>
      </div>
    </div>
  )
}

function Hint({ t }: { t: string }) {
  return <span className="hint" title={t}>ⓘ</span>
}

function OwnerPanel({ ctx, store }: { ctx: Ctx; store: StoreView }) {
  const { state, act } = ctx
  const [amount, setAmount] = useState('1000')
  const kop = Math.round(parseFloat(amount.replace(',', '.') || '0') * 100)
  return (
    <section className="card owner-card">
      <h2>👛 Деньги владельца</h2>
      <div className="owner-split">
        <div><span>Касса «{store.name}»</span><b>{rub(store.cash)}</b><small>деньги бизнеса</small></div>
        <div className="owner"><span>Ваш личный кошелёк</span><b>{rub(state.game.owner_cash)}</b><small>забрано себе всего</small></div>
      </div>
      <div className="row">
        <input type="number" min={1} value={amount} onChange={e => setAmount(e.target.value)} className="grow" />
        <span>₽</span>
        <button className="btn btn-primary" disabled={kop <= 0}
          onClick={() => act(api.withdraw(store.id, kop), { title: `Забрать ${rub(kop)} себе`, storeId: store.id })}>Забрать себе</button>
        <button className="btn" disabled={kop <= 0}
          onClick={() => act(api.deposit(store.id, kop), { title: `Вложить ${rub(kop)}`, storeId: store.id })}>Вложить обратно</button>
      </div>
      <p className="muted small">Изъятие уменьшает кассу, но не результат бизнеса. Если в кассе мало денег, поставки не пройдут. Вложить обратно можно только то, что лежит в кошельке.</p>
    </section>
  )
}

function TransferPanel({ ctx }: { ctx: Ctx }) {
  const { state, act } = ctx
  const [from, setFrom] = useState(state.stores[0].id)
  const [to, setTo] = useState(state.stores[1]?.id ?? state.stores[0].id)
  const [amount, setAmount] = useState('5000')
  const kop = Math.round(parseFloat(amount || '0') * 100)
  return (
    <section className="card">
      <h2>↔️ Перевод между точками</h2>
      <div className="row wrap">
        <select value={from} onChange={e => setFrom(+e.target.value)}>{state.stores.map(s => <option key={s.id} value={s.id}>{s.name} ({rub(s.cash)})</option>)}</select>
        <span>→</span>
        <select value={to} onChange={e => setTo(+e.target.value)}>{state.stores.map(s => <option key={s.id} value={s.id}>{s.name}</option>)}</select>
        <input type="number" value={amount} onChange={e => setAmount(e.target.value)} className="day-input" /> ₽
        <button className="btn" onClick={() => act(api.transfer(from, to, kop), { title: 'Перевод' })}>Перевести</button>
      </div>
      <p className="muted small">Две операции: «перевод отправлен» и «перевод получен». Сумма денег сети не меняется, в результат не входит.</p>
    </section>
  )
}
