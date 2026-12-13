const test = require('node:test')
const assert = require('node:assert/strict')
const { serverDays, serverDelivery } = require('../miniprogram/lib/time')
const { present } = require('../miniprogram/lib/store')

const now = Date.parse('2026-12-31T15:45:00Z')
const tomorrow = Date.parse('2027-01-01T00:00:00Z')
const slot = { id: String(tomorrow), startsAt: tomorrow, endsAt: tomorrow + 3600000 }
const address = { id: 'test-address', area: '示例小区', room: '2 栋', name: '陈女士', phone: '13800000000', tag: '家' }

test('server slots and promised receipt times use the station timezone', () => {
  const days = serverDays({ now, rules: {}, slots: [slot] })
  assert.equal(days[0].date, '1月1日')
  assert.equal(days[0].slots[0].display, '明天 08:00–09:00')
  assert.equal(serverDelivery(slot), '1月1日 08:00–09:00')
  assert.equal(serverDelivery({ ...slot, slotId: 'soon' }), '1月1日 09:00 前送达')
})

test('the WeChat client isolates local data, renews Redis sessions and reuses a lost request key', async () => {
  const storage = new Map()
  let logins = 0
  let transient = true
  let expired = false
  const posts = []
  const alerts = []
  global.wx = {
    getDeviceInfo() { return { platform: 'devtools' } },
    getStorageSync(key) { return structuredClone(storage.get(key)) },
    setStorageSync(key, value) { storage.set(key, structuredClone(value)) },
    showToast({ title }) { alerts.push(title) },
    request({ url, method, header, data, success, fail }) {
      const path = new URL(url).pathname
      const reply = (statusCode, body) => success({ statusCode, data: body })
      assert.ok(url.startsWith('http://127.0.0.1:8090/api/v1/'))
      if (path.endsWith('/session')) {
        assert.equal(method, 'POST')
        assert.equal(data.deviceKey, logins ? 'device-0001' : '')
        logins++
        return reply(200, { token: 'token-' + logins, deviceKey: logins === 1 ? 'device-0001' : '' })
      }
      if (path.endsWith('/catalog')) {
        return reply(200, {
          products: [{ id: 'island', name: '测试水', category: '桶装水', spec: '18.9L', returnable: true, price: 1900 }],
          rules: { ...require('../miniprogram/lib/rules'), depositPerBarrel: 3500 },
          now, slots: [slot]
        })
      }
      if (expired) {
        expired = false
        return reply(401, { code: 'unauthorized', message: '登录已过期' })
      }
      assert.equal(header.Authorization, 'Bearer token-' + logins)
      if (path.endsWith('/addresses')) return reply(200, { addresses: [address] })
      if (path.endsWith('/orders') && method === 'POST') {
        posts.push(header['Idempotency-Key'])
        assert.deepEqual(data, { items: { island: 2 }, addressId: address.id, slotId: slot.id, returns: 1, note: '', expectedTotal: 7300 })
        if (transient) { transient = false; return fail() }
        return reply(200, {
          state: 'pending', id: 'QY-example', address, createdAt: now, updatedAt: now,
          slotId: slot.id, startsAt: slot.startsAt, endsAt: slot.endsAt,
          lines: [{ id: 'island', name: '测试水', price: 1900, qty: 2, returnable: true }],
          returns: 1, subtotal: 3800, deposit: 3500, total: 7300
        })
      }
      assert.fail('unexpected request ' + path)
    }
  }

  const api = require('../miniprogram/lib/api')
  const store = require('../miniprogram/lib/store')
  const catalog = require('../miniprogram/lib/catalog')
  const remote = require('../miniprogram/lib/remote')
  store.updateCart('pure', 2)
  assert.equal(store.read().orders.length, 2)
  await api.switchLocal(true)
  assert.equal(remote.enabled(), true)
  assert.deepEqual(store.read().cart, {})
  assert.equal(store.read().orders.length, 0)
  expired = true
  await Promise.all([remote.addresses(), remote.addresses()])
  assert.equal(logins, 2)
  const days = await remote.loadCatalog()
  assert.equal(catalog.covers.length, 1)
  assert.equal(catalog.covers[0].amount, '19')
  assert.equal(catalog.depositAmount, '35')
  store.updateCart('island', 2)
  const items = store.read().cart
  const page = { data: {
    items, address: store.currentAddress(), slot: days[0].slots[0],
    note: '', fromCart: true, bill: catalog.summarize(items, 1)
  } }
  await assert.rejects(remote.submit(page), /无法连接/)
  assert.deepEqual(store.read().cart, { island: 2 })
  assert.equal(store.read().orders.length, 0)
  const order = await remote.submit(page)
  assert.equal(posts[0], posts[1])
  assert.match(posts[0], /^[a-z0-9_-]{16,64}$/)
  assert.deepEqual(store.read().cart, {})
  assert.equal(present(order, now + 60000).status, 'pending')
  assert.equal(order.bill.total, '73')
  assert.equal(order.bill.lines[0].lineAmount, '38')
  assert.equal(store.currentAddress().id, address.id)
  await api.switchLocal(false)
  catalog.resetProducts()
  assert.equal(catalog.covers.length, 3)
  assert.equal(catalog.depositAmount, '30')
  assert.deepEqual(store.read().cart, { pure: 2 })
  assert.equal(store.currentAddress().id, 'a1')
  assert.deepEqual(alerts, [])
})
