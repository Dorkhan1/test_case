import { useState } from 'react'
import type { DayStat } from '../api'
import { num, rub } from '../format'

/** Выручка и результат по дням (столбцы) + касса на конец дня (линия). Простой SVG без библиотек. */
export function BarLineChart({ data }: { data: DayStat[] }) {
  const [hover, setHover] = useState<number | null>(null)
  if (data.length === 0) return <p className="muted small">Пока нет данных — проживите хотя бы один день.</p>
  const W = 560, H = 200, P = { l: 8, r: 8, t: 10, b: 22 }
  const iw = W - P.l - P.r, ih = H - P.t - P.b
  const maxV = Math.max(1, ...data.map(d => d.revenue))
  const minR = Math.min(0, ...data.map(d => d.result))
  const span = maxV - minR
  const y = (v: number) => P.t + ih - ((v - minR) / span) * ih
  const maxC = Math.max(1, ...data.map(d => d.cash_end))
  const minC = Math.min(0, ...data.map(d => d.cash_end))
  const yc = (v: number) => P.t + ih - ((v - minC) / (maxC - minC || 1)) * ih
  const bw = iw / data.length
  const h = hover !== null ? data[hover] : data[data.length - 1]
  return (
    <div className="chart">
      <div className="chart-legend small">
        <span><i className="sw rev" /> Выручка</span><span><i className="sw res" /> Результат</span><span><i className="sw cash" /> Касса на конец дня</span>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" onMouseLeave={() => setHover(null)}>
        <line x1={P.l} x2={W - P.r} y1={y(0)} y2={y(0)} className="axis" />
        {data.map((d, i) => {
          const x = P.l + i * bw
          return (
            <g key={d.day} onMouseEnter={() => setHover(i)}>
              <rect x={x} y={P.t} width={bw} height={ih} fill="transparent" />
              <rect x={x + bw * 0.12} y={y(d.revenue)} width={bw * 0.38} height={Math.max(0, y(0) - y(d.revenue))} className="bar-rev" />
              <rect x={x + bw * 0.5} y={d.result >= 0 ? y(d.result) : y(0)} width={bw * 0.38} height={Math.abs(y(d.result) - y(0))}
                className={d.result >= 0 ? 'bar-res' : 'bar-neg'} />
              {(data.length <= 15 || i % Math.ceil(data.length / 10) === 0) && <text x={x + bw / 2} y={H - 6} className="tick">{d.day}</text>}
            </g>
          )
        })}
        <polyline className="line-cash" points={data.map((d, i) => `${P.l + i * bw + bw / 2},${yc(d.cash_end)}`).join(' ')} />
        {hover !== null && <line x1={P.l + hover * bw + bw / 2} x2={P.l + hover * bw + bw / 2} y1={P.t} y2={P.t + ih} className="cursor" />}
      </svg>
      <div className="chart-tip small">
        День {h.day}: выручка <b>{rub(h.revenue)}</b>, результат <b className={h.result < 0 ? 'bad' : 'good'}>{rub(h.result)}</b>,
        чеков {num(h.checks)}, упущено {num(h.lost_qty)} шт, касса <b>{rub(h.cash_end)}</b>
      </div>
    </div>
  )
}

export interface Series { name: string; cls: string; values: (number | null)[]; dashed?: boolean }

/** Несколько линий по дням (для адаптации: факт спроса vs прогноз). */
export function MultiLine({ days, series, marks }: { days: number[]; series: Series[]; marks?: { day: number; label: string }[] }) {
  const [hover, setHover] = useState<number | null>(null)
  if (days.length === 0) return <p className="muted small">История появится после первого закрытого дня.</p>
  const W = 560, H = 190, P = { l: 30, r: 8, t: 10, b: 22 }
  const iw = W - P.l - P.r, ih = H - P.t - P.b
  const all = series.flatMap(s => s.values.filter((v): v is number => v !== null))
  const maxV = Math.max(1, ...all) * 1.1
  const x = (i: number) => P.l + (days.length === 1 ? iw / 2 : (i / (days.length - 1)) * iw)
  const y = (v: number) => P.t + ih - (v / maxV) * ih
  const idx = hover ?? days.length - 1
  return (
    <div className="chart">
      <div className="chart-legend small">{series.map(s => <span key={s.name}><i className={`sw ${s.cls}`} /> {s.name}</span>)}</div>
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" onMouseLeave={() => setHover(null)}
        onMouseMove={e => {
          const r = (e.currentTarget as SVGSVGElement).getBoundingClientRect()
          const px = ((e.clientX - r.left) / r.width) * W
          setHover(Math.max(0, Math.min(days.length - 1, Math.round(((px - P.l) / iw) * (days.length - 1)))))
        }}>
        {[0, 0.5, 1].map(f => (
          <g key={f}><line x1={P.l} x2={W - P.r} y1={y(maxV * f / 1.1)} y2={y(maxV * f / 1.1)} className="grid" />
            <text x={2} y={y(maxV * f / 1.1) + 4} className="tick-l">{num(maxV * f / 1.1)}</text></g>
        ))}
        {marks?.map(m => {
          const i = days.indexOf(m.day)
          return i < 0 ? null : <g key={`${m.day}${m.label}`}><line x1={x(i)} x2={x(i)} y1={P.t} y2={P.t + ih} className="mark-line" /><text x={x(i) + 3} y={P.t + 10} className="tick-l">{m.label}</text></g>
        })}
        {series.map(s => (
          <polyline key={s.name} className={`ml ${s.cls} ${s.dashed ? 'dashed' : ''}`}
            points={s.values.map((v, i) => (v === null ? null : `${x(i)},${y(v)}`)).filter(Boolean).join(' ')} />
        ))}
        {days.map((d, i) => (days.length <= 15 || i % Math.ceil(days.length / 10) === 0) && <text key={d} x={x(i)} y={H - 6} className="tick">{d}</text>)}
        <line x1={x(idx)} x2={x(idx)} y1={P.t} y2={P.t + ih} className="cursor" />
      </svg>
      <div className="chart-tip small">
        День {days[idx]}: {series.map(s => <span key={s.name}> {s.name}: <b>{s.values[idx] === null ? '—' : num(s.values[idx]!, 1)}</b>;</span>)}
      </div>
    </div>
  )
}
