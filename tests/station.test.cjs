const test = require('node:test')
const assert = require('node:assert/strict')
const { computeBill, applyQuote, vouchers } = require('../miniprogram/lib/benefits')
const { summarize } = require('../miniprogram/lib/catalog')
const { renderOrder, fen } = require('../miniprogram/lib/work')
const share = require('../miniprogram/lib/share')

function instance(page) {
  let p
  global.Page = options => {
    p = { ...options, data: structuredClone(options.data), setData(patch) { Object.assign(this.data, patch) } }
  }
  const path = require.resolve('../miniprogram/pages/' + page + '/index')
  delete require.cache[path]
  require(path)
  delete global.Page
  return p
}
const e = (id, delta) => ({ currentTarget: { dataset: { id, delta } } })
const account = {
  member: { balance: 2800, role: 'customer' },
  coupons: [{ id: 'coupon', amount: 500, minimum: 1500, expiresAt: Date.parse('2026-12-31T20:30:00Z') }]
}

test('default return quantity follows the cart and explicit zero survives quantity changes', () => {
  global.wx = { getStorageSync() {}, setStorageSync() {}, getWindowInfo() { return { windowWidth: 390, statusBarHeight: 47 } } }
  const page = instance('checkout')
  page.onLoad({ buy: 'island', qty: '1' })
  page.onShow()
  page.adjust(e('island', 1))
  assert.equal(page.data.bill.returns, 2)
  assert.equal(page.data.bill.total, '36')
  page.adjust(e('returns', -1))
  page.adjust(e('returns', -1))
  page.adjust(e('island', 1))
  assert.equal(page.data.bill.returns, 0)
  assert.equal(page.data.bill.total, '144')
  page.onShow()
  assert.equal(page.data.bill.returns, 0)
})

test('checkout uses total cents and asks the station for deposit eligibility only when needed', () => {
  const pending = computeBill(summarize({ island: 1 }, 0), account, 'coupon', true)
  assert.equal(pending.needsQuote, true)
  assert.equal(pending.cashDue, '—')
  const quote = { total: 4300, subtotal: 1800, returns: 0, extra: { discount: 500, walletPaid: 2300, cashDue: 2000 } }
  const bill = applyQuote(pending, quote, account.member.balance)
  assert.equal(bill.depositLimited, true)
  assert.throws(() => applyQuote(pending, { ...quote, total: 1000 }, 2800), /重新确认/)
  assert.throws(() => applyQuote(pending, { ...quote, extra: { ...quote.extra, cashDue: -1 } }, 2800), /重新确认/)
  assert.throws(() => applyQuote(pending, quote, 1999), /重新确认/)
  assert.equal(bill.discount, '5')
  assert.equal(bill.walletPaid, '23')
  assert.equal(bill.total, '43')
  assert.equal(bill.cashDue, '20')
  assert.equal(bill.method, '余额及货到付款')
  const free = computeBill(summarize({ island: 1 }), account, 'coupon', true)
  assert.equal(free.needsQuote, false)
  assert.equal(free.cashDue, '0')
  assert.equal(free.walletCents, 1300)
  const partial = computeBill(summarize({ island: 2 }, 0), account, 'coupon', true)
  assert.equal(partial.needsQuote, false)
  assert.equal(partial.walletCents, 2800)
  assert.equal(partial.cashDue, '63')
  const off = computeBill(summarize({ island: 1 }, 0), account, 'coupon', false)
  assert.equal(off.needsQuote, false)
  assert.equal(off.walletCents, 0)
  assert.equal(off.cashDue, '43')
  const tooSmall = computeBill(summarize({ spring: 1 }), account, 'coupon', false)
  assert.equal(tooSmall.discount, '0')
  assert.equal(tooSmall.couponId, '')
  assert.equal(tooSmall.cashDue, '10')
  assert.equal(vouchers(account.coupons)[0].expiry, '2027-01-01 04:30')
  assert.equal(fen('9.05'), 905)
  assert.equal(fen('0.99'), 99)
  for (const value of ['-35', '1.239', 'NaN', '', '1e-2']) assert.equal(fen(value), -1)
})

test('worker privileges follow courier assignment separately from acceptance', () => {
  const order = {
    state: 'accepted', id: 'X', total: 3600, address: { area: '测试小区' }, lines: [], createdAt: 1797170400000,
    startsAt: 1797170400000, endsAt: 1797174000000, extra: { acceptedBy: 'A', courier: 'B', cashDue: 3600 }
  }
  const permitted = (role, code) => renderOrder(order, { role, code }).actions.map(a => a.key)
  assert.deepEqual(permitted('courier', 'A'), [])
  assert.deepEqual(permitted('courier', 'B'), ['dispatch'])
  assert.deepEqual(permitted('owner', 'O'), ['cancel', 'assign', 'dispatch'])
  order.state = 'done'
  assert.deepEqual(permitted('courier', 'B'), ['collect'])
  order.extra.collectedAt = 1
  assert.deepEqual(permitted('courier', 'B'), [])
  order.extra.legacy = true
  order.extra.collectedAt = 0
  assert.deepEqual(permitted('owner', 'O'), [])
})

test('product and station shares never include identity, staff codes or customer data', async () => {
  const storage = new Map()
  global.wx = {
    getDeviceInfo: () => ({ platform: 'ios' }), request() {},
    getStorageSync: k => storage.get(k), setStorageSync: (k, v) => storage.set(k, v), removeStorageSync: k => storage.delete(k)
  }
  const token = 'af'.repeat(12)
  share.setMember('private-data')
  assert.equal(share.shareFor('island').path, '/pages/home/index?sku=island')
  share.setMember(token)
  assert.equal(share.shareFor('island').path, '/pages/home/index?sku=island&invite=' + token)
  assert.equal(share.timeline().query, 'invite=' + token)
  assert.ok(!share.shareFor('x&phone=13800000000').path.includes('phone'))
  share.remember({ invite: token })
  share.remember({ invite: 'a'.repeat(24) })
  const requests = []
  await share.attribute((path, options) => requests.push([path, options]))
  await share.attribute(() => assert.fail('Already attributed'))
  assert.deepEqual(requests, [['/referral', { method: 'POST', data: { token } }]])
})

test('regular users cannot navigate to a staff page from their profile', () => {
  const paths = []
  global.wx = { navigateTo: ({ url }) => paths.push(url) }
  const profile = instance('profile')
  profile.data.member = account.member
  profile.work()
  assert.deepEqual(paths, [])
  profile.data.member = { role: 'courier' }
  profile.work()
  assert.deepEqual(paths, ['/pages/work/index'])
})
