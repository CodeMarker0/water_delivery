const assert = require('node:assert/strict')
const test = require('node:test')
const api = require('../miniprogram/lib/api')
const remote = require('../miniprogram/lib/remote')
const catalog = require('../miniprogram/lib/catalog')
const store = require('../miniprogram/lib/store')
const { shop } = require('../miniprogram/lib/shop')

const origin = 'https://water.byterunning.cn'
const version = 'a'.repeat(32)
const storage = new Map()
const requests = []
let enabled = false
let logins = 0

function client() {
  global.wx = {
    getDeviceInfo: () => ({ platform: 'ios' }),
    getStorageSync: key => storage.get(key),
    setStorageSync: (key, value) => storage.set(key, structuredClone(value)),
    login({ success }) { logins++; success({ code: 'one-time-code' }) },
    request({ url, data, header, success }) {
      assert.ok(url.startsWith(origin + '/api/v1/'))
      const path = new URL(url).pathname.slice(7)
      requests.push(path)
      if (path === '/catalog') {
        assert.equal(header.Authorization, undefined)
        const now = Date.now()
        return success({ statusCode: 200, data: {
          products: [{ id: 'island', name: '清屿', price: 1800, category: '桶装水' }],
          rules: {}, assetVersion: version, orderingEnabled: enabled, now,
          slots: [{ id: String(now + 3600000), startsAt: now + 3600000, endsAt: now + 7200000 }]
        } })
      }
      if (path === '/session') {
        assert.deepEqual(data, { code: 'one-time-code' })
        return success({ statusCode: 200, data: { token: 'testing' } })
      }
      assert.equal(header.Authorization, 'Bearer testing')
      if (path === '/addresses') return success({ statusCode: 200, data: { addresses: [] } })
      if (path === '/orders') return success({ statusCode: 200, data: { orders: [], limit: 50 } })
      assert.fail('Unexpected route ' + path)
    }
  }
}

test.beforeEach(() => {
  requests.length = 0
  storage.clear()
  enabled = false
  logins = 0
  client()
})

test('production never uses the development device key or sample orders', async () => {
  storage.set('qingyu.use-local-api.v1', true)
  assert.equal(api.origin(), origin)
  assert.equal(api.canSwitch(), false)
  await assert.rejects(api.switchMode('local'), /仅支持微信开发者工具/)
  assert.deepEqual(store.read().orders, [])
  await Promise.all([remote.loadCatalog(), remote.canOrder()])
  assert.equal(remote.catalogOnly(), true)
  assert.deepEqual(requests, ['/catalog'])
  await assert.rejects(remote.addresses(), /暂未开放下单/)
  assert.equal(logins, 0)
})

test('immutable images fall back to bundled photos without a retry loop', async () => {
  await remote.loadCatalog()
  const item = catalog.product('island')
  assert.equal(item.image, origin + '/assets/' + version + '/products/island.jpg')
  assert.equal(catalog.covers[0].image, origin + '/assets/' + version + '/covers/island.jpg')
  const page = { ...shop, data: { list: [item], selected: item }, setData(patch) { Object.assign(this.data, patch) } }
  page.imageError({ currentTarget: { dataset: { id: 'island' } } })
  page.imageError({ currentTarget: { dataset: { id: 'island', cover: '1' } } })
  assert.equal(page.data.selected.image, '/assets/products/island.jpg')
  assert.equal(page.data.covers[0].image, '/assets/covers/island.jpg')
  assert.equal(catalog.useBundledImage('island'), false)
})

test('the public catalog itself stays anonymous and concurrent private requests share one login', async () => {
  enabled = true
  await remote.loadCatalog()
  assert.equal(remote.catalogOnly(), false)
  assert.equal(logins, 0)
  await Promise.all([remote.orders(), remote.addresses()])
  assert.equal(logins, 1)
  assert.equal(api.signedIn(), true)
  assert.deepEqual(store.read().addresses, [])
  assert.equal(requests.filter(p => p === '/session').length, 1)
})

test('checkout keeps the existing price and quantities if a CDN image fails', async () => {
  await remote.loadCatalog()
  let checkout
  global.Page = options => { checkout = options }
  require('../miniprogram/pages/checkout/index')
  delete global.Page
  const bill = catalog.summarize({ island: 2 })
  assert.ok(bill.lines[0].image.startsWith(origin))
  checkout.data = { bill }
  let changes = 0
  checkout.setData = patch => { changes++; Object.assign(checkout.data, patch) }
  const event = { currentTarget: { dataset: { id: 'island' } } }
  checkout.imageError(event)
  checkout.imageError(event)
  assert.equal(changes, 1)
  assert.deepEqual(checkout.data.bill, {
    ...bill, lines: [{ ...bill.lines[0], image: '/assets/products/island.jpg' }]
  })
})
