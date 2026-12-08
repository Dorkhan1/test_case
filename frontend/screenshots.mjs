// Сквозной сценарий проверки + скриншоты для README.
// Запуск: сервер на :8080 (go run ./cmd/server -db /tmp/demo.db), затем
//   cd frontend && node screenshots.mjs [http://localhost:8080] [../docs/screenshots]
// Использует установленный Google Chrome (playwright-core, без скачивания браузеров).
// ВНИМАНИЕ: начинает новую игру на указанном сервере.
import { chromium } from 'playwright-core'
import { mkdirSync } from 'node:fs'

const BASE = process.argv[2] ?? 'http://localhost:8080'
const OUT = process.argv[3] ?? '../docs/screenshots'
mkdirSync(OUT, { recursive: true })

const api = async (method, path, body) => {
  const r = await fetch(BASE + path, { method, headers: { 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
  const d = await r.json()
  if (!r.ok) throw new Error(`${path}: ${d.error}`)
  return d
}
const sleep = ms => new Promise(r => setTimeout(r, ms))

const browser = await chromium.launch({ channel: 'chrome' })
const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1.5 })
page.on('pageerror', e => console.error('PAGE ERROR', e))
const shot = async (name, opts = {}) => { await page.screenshot({ path: `${OUT}/${name}.png`, ...opts }); console.log('✓', name) }
const tab = async label => { await page.locator('.tabs button', { hasText: label }).click(); await sleep(600) }

// 0. Новая игра с фиксированным seed — скриншоты воспроизводимы.
await api('POST', '/api/game/new', { seed: 42 })
await page.goto(BASE)
await page.evaluate(() => localStorage.clear())
await page.reload()
await sleep(800)
await shot('01-start')

// 1. Заказать поставки: товар едет 3 рабочих часа, деньги зарезервированы.
const row = page.locator('table.products tbody tr', { hasText: 'Вода' })
await row.locator('input.qty-input').fill('30')
await row.locator('button', { hasText: '🚚' }).click()
await sleep(400)
for (const name of ['Газировка', 'Чипсы', 'Шоколадка', 'Жвачка']) {
  const r = page.locator('table.products tbody tr', { hasText: name })
  await r.locator('input.qty-input').fill('20')
  await r.locator('button', { hasText: '🚚' }).click()
  await sleep(250)
}
await shot('02-delivery')
// Машины приехали (3 часа), продаём 1 шт. вручную.
await api('POST', '/api/sim/advance', { hours: 3 })
await page.reload()
await sleep(800)
await row.locator('button', { hasText: 'Продать' }).click()
await sleep(500)
await shot('03-after-sale')

// 2. Игра идёт: покупатели в сцене.
await page.locator('button', { hasText: '▶ Играть' }).click()
await sleep(4200)
await shot('04-scene-customers', { clip: { x: 0, y: 0, width: 1440, height: 640 } })
await page.locator('button', { hasText: 'Пауза' }).click()
await sleep(1200)

// 3. Правило автоматизации через интерфейс.
await tab('Автоматизация')
await page.locator('.rule-form select').nth(1).selectOption('forecast')
await page.locator('.rule-form select').nth(2).selectOption('forecast')
await page.locator('.rule-form select').nth(3).selectOption('partial')
await sleep(500)
await shot('05-rule-builder')
await page.locator('button', { hasText: 'Создать правило' }).click()
await sleep(800)

// 4. Большой поток операций: 10 дней.
await page.locator('.gen select').selectOption('14')
await page.locator('.gen button', { hasText: 'Сгенерировать' }).click()
await sleep(2500)
await shot('06-automation-after-generate')

// 5. Журнал операций с фильтром.
await tab('Операции')
await sleep(600)
await shot('07-operations')
await page.locator('.filters select').first().selectOption('delivery')
await page.locator('.filters select').nth(1).selectOption('rule')
await sleep(800)
await page.locator('table.ops tbody tr').first().click()
await sleep(700)
await shot('08-operation-detail')
await page.keyboard.press('Escape')

// 6. Забрать деньги себе и сверить итоги.
await tab('Финансы')
await page.locator('.owner-card input').fill('3000')
await page.locator('.owner-card button', { hasText: 'Забрать себе' }).click()
await sleep(600)
await page.locator('button', { hasText: 'Сверить' }).click()
await sleep(900)
await shot('09-finance-reconcile', { fullPage: true })

// 7. Развитие: переезд в магазин, затем сеть.
await tab('Развитие')
await shot('10-growth-requirements')
const upgradeBtn = page.locator('button', { hasText: 'Переехать в магазин' })
if (await upgradeBtn.isEnabled()) { await upgradeBtn.click(); await sleep(800) }
// правило «по прогнозу» уже охватывает новые товары; добиваем до сети
for (let i = 0; i < 30; i++) {
  const st = await api('GET', '/api/state')
  if (st.game.stage === 2 && st.requirements.every(r => r.ok)) {
    await api('POST', '/api/upgrade', { location: 'office', name: 'Магазин у бизнес-центра' }); break
  }
  if (st.game.stage === 1 && st.requirements.every(r => r.ok)) { await api('POST', '/api/upgrade', {}); continue }
  await api('POST', '/api/sim/generate', { days: 1 })
}
for (let i = 0; i < 20; i++) {
  const st = await api('GET', '/api/state')
  if (st.stores.length >= 3) break
  if (st.requirements.every(r => r.ok)) { await api('POST', '/api/branches', { from_store: 1, location: 'suburb' }); continue }
  await api('POST', '/api/sim/generate', { days: 1 })
}
await api('POST', '/api/sim/generate', { days: 7 })
await page.reload()
await sleep(1000)
await tab('Развитие')
await shot('11-growth-chain', { fullPage: true })

// 8. Адаптация после накопления данных (филиал у бизнес-центра — кофе выше плана).
await page.locator('.store-switch button').nth(1).click()
await tab('Адаптация')
await page.locator('.card-head select').first().selectOption('coffee')
await sleep(800)
await shot('12-adaptation', { fullPage: true })

// 9. Магазин сети и лента событий.
await tab('Магазин')
await page.locator('button', { hasText: '▶ Играть' }).click()
await sleep(4500)
await shot('13-chain-shop')
await page.locator('button', { hasText: 'Пауза' }).click()

// 10. Узкий экран.
await page.setViewportSize({ width: 390, height: 844 })
await sleep(800)
await shot('14-mobile-shop', { fullPage: false })
await tab('Операции')
await shot('15-mobile-operations', { fullPage: false })
await tab('Финансы')
await shot('16-mobile-finance', { fullPage: false })

const checks = await api('GET', '/api/reconcile')
console.log('Сверка:', checks.every(c => c.ok) ? 'всё сошлось' : checks.filter(c => !c.ok))
const st = await api('GET', '/api/state')
console.log(`Итог: день ${st.game.day}, этап ${st.stage.name}, точек ${st.stores.length}, операций ${st.ops_count}`)
await browser.close()
