const test = require('node:test')
const assert = require('node:assert/strict')
const { products, covers, matches, summarize, step, money } = require('../miniprogram/lib/catalog')
const { depositPerBarrel, quantityLimit } = require('../miniprogram/lib/rules')
const { normalized, validationError } = require('../miniprogram/lib/address')
const { deliveryDays, findSlot, deliveryLabel } = require('../miniprogram/lib/time')

test('all covers and common searches lead to the expected items', () => {
  assert.equal(new Set(products.map(p => p.id)).size, products.length)
  for (const cover of covers) {
    assert.ok(products.some(p => p.id === cover.id && p.amount === cover.amount))
  }
  const ids = text => matches(text).map(p => p.id)
  assert.deepEqual(ids('清屿山泉'), ['island', 'island-small'])
  assert.deepEqual(ids('18.9 升'), ['island', 'pump'])
  assert.deepEqual(ids('550ml x 24'), ['spring-case'])
  assert.deepEqual(ids('555 毫升'), ['pure'])
  for (const word of ['农夫山泉', '怡宝', '桶装水', '瓶装水', '抽水器']) assert.ok(ids(word).length)
  assert.deepEqual(ids('   '), [])
  assert.deepEqual(ids('无此商品'), [])
})

test('cart changes never mutate the previous selection or add unknown items', () => {
  const cart = { spring: 1 }
  assert.deepEqual(step(cart, 'spring', -1), {})
  assert.deepEqual(step(cart, 'island', 10000), { spring: 1, island: quantityLimit })
  assert.deepEqual(step(cart, 'unknown', 1), cart)
  assert.deepEqual(step(cart, 'spring', 1.25), cart)
  assert.deepEqual(cart, { spring: 1 })
  assert.equal(summarize({ spring: -1, pure: 1.5, unknown: 1 }).count, 0)
})

test('only returnable barrels accrue a deposit, capped at this purchase', () => {
  assert.equal(summarize({ island: 3, 'island-small': 2, pure: 1 }).returns, 3)
  assert.equal(summarize({ island: 3 }).deposit, '0')
  assert.equal(summarize({ island: 3 }, 0).deposit, '90')
  const cart = { island: 2, spring: 1, pure: 1, pump: 1 }
  const bill = summarize(cart, 1)
  assert.equal(bill.count, 5)
  assert.equal(bill.barrels, 2)
  assert.equal(bill.subtotal, '107')
  assert.equal(bill.deposit, '30')
  assert.equal(bill.total, '137')
  assert.equal(bill.lines[0].lineAmount, '36')
  assert.equal(summarize(cart, 9).total, '107')
  assert.equal(summarize(cart, -1).total, '167')
  assert.equal(summarize({ island: 1 }, 2).returns, 1)
  assert.equal(summarize({ 'island-small': 3 }, 1).deposit, '0')
  assert.equal(money(1234), '12.34')
})

test('prices and quantities stay consistent for the full supported barrel range', () => {
  for (let qty = 0; qty <= quantityLimit; qty++) {
    for (const returned of [-2, 0, 1, qty - 1, qty, qty + 1]) {
      const bill = summarize({ island: qty }, returned)
      assert.ok(bill.returns >= 0 && bill.returns <= qty)
      assert.equal(bill.total, money(qty * 1800 + (qty - bill.returns) * depositPerBarrel))
    }
  }
})

test('service window handles opening, last delivery, closing and year rollover', () => {
  const date = (h, m, s = 0) => new Date(2026, 11, 31, h, m, s).getTime()
  const first = ms => deliveryDays(ms)[0].slots[0]
  assert.equal(first(date(6, 0)).display, '今天 08:00–09:00')
  assert.equal(first(date(8, 0)).id, 'soon')
  assert.equal(first(date(20, 30)).id, 'soon')
  assert.equal(deliveryLabel(first(date(20, 30)), date(20, 30)), '12月31日 21:00 前送达')
  assert.equal(first(date(20, 30, 1)).display, '明天 08:00–09:00')
  assert.equal(deliveryLabel(first(date(23, 59)), date(23, 59)), '1月1日 08:00–09:00')
  assert.equal(deliveryDays(date(12, 1)).length, 3)
  assert.ok(!findSlot(deliveryDays(date(23, 59)), 'soon'))
})

test('slots exclude expired reservations and preserve the selected date', () => {
  const now = new Date(2026, 5, 18, 9, 15).getTime()
  const slot = deliveryDays(now)[0].slots[1]
  assert.equal(slot.display, '今天 10:00–11:00')
  assert.equal(findSlot(deliveryDays(now + 16 * 60000), slot.id), null)
  const tomorrow = deliveryDays(now)[1].slots[0]
  assert.equal(tomorrow.display, '明天 08:00–09:00')
  assert.equal(findSlot(deliveryDays(now + 16 * 3600000), tomorrow.id).display, '今天 08:00–09:00')
})

test('address input trims whitespace and rejects missing contact or location fields', () => {
  const valid = normalized({ name: '  林  ', phone: '13800000000', area: '示例小区 ', room: ' 101', tag: '家' })
  assert.equal(validationError(valid), '')
  assert.equal(valid.area, '示例小区')
  for (const key of ['name', 'phone', 'area', 'room']) assert.ok(validationError({ ...valid, [key]: '' }))
  assert.ok(validationError({ ...valid, phone: '11111111111' }))
})
