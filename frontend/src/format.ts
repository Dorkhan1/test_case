import type { GameState, Product } from './api'

const nf = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 0 })
const nf2 = new Intl.NumberFormat('ru-RU', { minimumFractionDigits: 2, maximumFractionDigits: 2 })

/** Копейки → «1 234 ₽» (копейки показываются, только если они есть). */
export function rub(kop: number, opts: { sign?: boolean } = {}): string {
  const neg = kop < 0
  const abs = Math.abs(kop)
  const s = abs % 100 === 0 ? nf.format(abs / 100) : nf2.format(abs / 100)
  const sign = neg ? '−' : opts.sign && kop > 0 ? '+' : ''
  return `${sign}${s} ₽`
}

export function num(n: number, digits = 0): string {
  return new Intl.NumberFormat('ru-RU', { maximumFractionDigits: digits }).format(n)
}

export function signed(n: number): string {
  return n > 0 ? `+${num(n)}` : n < 0 ? `−${num(-n)}` : '0'
}

export function time(day: number, hour: number): string {
  return `День ${day}, ${String(hour).padStart(2, '0')}:00`
}

export function productMap(s: GameState): Record<string, Product> {
  return Object.fromEntries(s.products.map(p => [p.id, p]))
}

export const OP_TYPES: Record<string, { label: string; icon: string; color: string }> = {
  order_placed: { label: 'Заказ поставщику', icon: '📝', color: 'var(--blue)' },
  delivery: { label: 'Поставка', icon: '🚚', color: 'var(--blue)' },
  sale: { label: 'Продажа', icon: '💰', color: 'var(--green)' },
  lost_sale: { label: 'Не купили', icon: '😞', color: 'var(--muted)' },
  expense: { label: 'Расход', icon: '🧾', color: 'var(--red)' },
  withdrawal: { label: 'Забрал владелец', icon: '👛', color: 'var(--purple)' },
  deposit: { label: 'Вложил владелец', icon: '🏦', color: 'var(--purple)' },
  investment: { label: 'Инвестиция', icon: '🏗️', color: 'var(--orange)' },
  transfer_out: { label: 'Перевод: отправлен', icon: '↗️', color: 'var(--muted)' },
  transfer_in: { label: 'Перевод: получен', icon: '↘️', color: 'var(--muted)' },
  order_rejected: { label: 'Заказ отклонён', icon: '⛔', color: 'var(--red)' },
  price_change: { label: 'Смена цены', icon: '🏷️', color: 'var(--muted)' },
}

export const SOURCES: Record<string, string> = {
  player: 'Игрок', customer: 'Покупатель', rule: 'Правило', system: 'Система',
}

export const CATEGORIES: Record<string, string> = {
  drinks: 'Напитки', snacks: 'Перекусы', grocery: 'Бакалея', fresh: 'Свежее',
}
