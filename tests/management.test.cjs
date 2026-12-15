const test = require('node:test')
const assert = require('node:assert/strict')
const vm = require('node:vm')
const catalog = require('../miniprogram/lib/catalog')
const store = require('../miniprogram/lib/store')
const remote = require('../miniprogram/lib/remote')
const { uploadPhoto } = require('../miniprogram/lib/photo')
const { period, staffProducts, displayMember } = require('../miniprogram/lib/management')

const dataset = values => ({ currentTarget: { dataset: values } })
function page(name) {
  let p
  global.Page = obj => { p = { ...obj, data: structuredClone(obj.data), setData(change) { Object.assign(this.data, change) } } }
  const file = require.resolve('../miniprogram/pages/' + name + '/index')
  delete require.cache[file]
  require(file)
  delete global.Page
  return p
}
const mockWx = () => ({
  getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
  getStorageSync: () => undefined, setStorageSync() {}, showToast() {}
})

test('untracked stock remains unlimited; zero, low and changed quantities are explicit', () => {
  const alerts = []
  global.wx = { ...mockWx(), showToast: o => alerts.push(o.title) }
  const normal = catalog.products.map(p => ({ ...p }))
  try {
    const update = n => catalog.applyProducts(normal.map(p => p.id === 'island' ? { ...p, stock: n } : p), {})
    update(3)
    assert.equal(catalog.limitFor('island'), 3)
    assert.equal(catalog.product('island').stockHint, '仅剩 3 桶')
    assert.equal(store.updateCart('island', 3), true)
    assert.equal(store.updateCart('island', 1), false)
    assert.match(alerts[0], /仅剩 3/)
    update(1)
    assert.match(catalog.summarize(store.read().cart).shortage, /仅剩 1/)
    assert.equal(store.updateCart('island', -1), true)
    assert.equal(store.read().cart.island, 2)
    update(0)
    assert.equal(catalog.product('island').soldOut, true)
    assert.equal(catalog.covers[0].soldOut, true)
    assert.equal(store.updateCart('island', 1), false)
    assert.equal(store.updateCart('island', -2), true)
    assert.equal(store.read().cart.island, undefined)
    update(undefined)
    assert.equal(catalog.limitFor('island'), catalog.limit)
    assert.equal(catalog.product('island').soldOut, false)
  } finally { catalog.resetProducts() }
})

test('catalog accepts only immutable same-origin photo keys and falls back to the bundled asset', () => {
  const key = 'a'.repeat(64)
  const origin = 'https://station.test'
  const product = { ...catalog.product('island'), imageKey: key }
  assert.equal(catalog.productPhoto(product, '', origin), origin + '/api/v1/product-images/' + key + '.jpg')
  assert.equal(catalog.productPhoto(product, '', origin, 'database'), origin + '/api/v1/catalog-images/' + key + '.jpg')
  assert.equal(catalog.productPhoto({ ...product, imageKey: '../evil' }, '', origin), '/assets/products/island.jpg')
  try {
    catalog.applyProducts([product], {}, '', origin)
    assert.equal(catalog.product('island').image, catalog.covers[0].image)
    assert.equal(catalog.useBundledImage('island'), true)
    assert.equal(catalog.useBundledImage('island'), false)
  } finally { catalog.resetProducts() }
})

test('optional product CDN falls back to the correct origin and then to a local asset', () => {
  const origin = 'https://station.test'
  const imageKey = '1a'.repeat(32)
  const imageUrl = 'https://images.test/photos/products/' + imageKey + '.jpg'
  const item = { ...catalog.product('island'), imageKey, imageUrl }
  const local = origin + '/api/v1/product-images/' + imageKey + '.jpg'
  const privateURL = origin + '/api/v1/object-images/' + imageKey + '.jpg'
  assert.deepEqual(catalog.photoSources(item, '', origin, 'files'), { image: local })
  assert.deepEqual(catalog.photoSources(item, '', origin, 's3'), { image: imageUrl, originImage: privateURL })
  for (const url of [imageUrl + '?token=private', imageUrl.replace('https:', 'http:'), imageUrl.replace(imageKey, '0'.repeat(64)), 'https://a:b@images.test/' + imageKey + '.jpg']) {
    assert.equal(catalog.photoSources({ ...item, imageUrl: url }, '', origin, 's3').image, privateURL)
  }
  try {
    catalog.applyProducts([item], {}, '', origin, 's3-files')
    for (const cover of [false, true]) {
      const p = cover ? catalog.covers[0] : catalog.products[0]
      assert.equal(p.image, imageUrl)
      assert.equal(catalog.useBundledImage('island', cover), true)
      assert.equal(p.image, local)
      assert.equal(catalog.useBundledImage('island', cover), true)
      assert.match(p.image, /^\/assets\//)
      assert.equal(catalog.useBundledImage('island', cover), false)
    }
  } finally { catalog.resetProducts() }
})

test('photo requests carry binary bridged buffers, ordered final chunk, and no per-file paths', async () => {
  let payload = vm.runInNewContext('new ArrayBuffer(46451)')
  assert.equal(payload instanceof ArrayBuffer, false)
  const parts = []
  const key = 'd'.repeat(64)
  global.wx = {
    ...mockWx(), getDeviceInfo: () => ({ platform: 'devtools' }), getStorageSync: k => k.includes('use-local-api') ? 'local' : '',
    getFileSystemManager: () => ({ readFile({ success }) { success({ data: payload }) } }),
    request({ url, data, header, success }) {
      if (url.endsWith('/session')) return success({ statusCode: 200, data: { token: 'fixture' } })
      assert.equal(header.Authorization, 'Bearer fixture')
      assert.equal(header['content-type'], 'application/octet-stream')
      assert.ok(!url.includes('wxfile:'))
      parts.push([new URL(url).searchParams.get('part'), data.byteLength])
      success({ statusCode: 201, data: { imageKey: key } })
    }
  }
  assert.equal(await uploadPhoto('wxfile://test', 'files'), key)
  assert.equal(await uploadPhoto('wxfile://test', 'database'), key)
  assert.deepEqual(parts, [[null, 46451], ['0', 20480], ['1', 20480], ['2', 5491]])
  payload = new ArrayBuffer(5 * 1024 * 1024 + 1)
  await assert.rejects(uploadPhoto('wxfile://test', 'files'), /5 MB/)
  assert.equal(parts.length, 4)
})

test('inventory adjustment includes the observed version and does not overwrite a competing sale', async t => {
  global.wx = mockWx()
  let stock = 3
  const data = () => ({ products: [{ id: 'new', name: '新商品', price: 1000, stock, unit: '桶', stockVersion: 7 }], inventoryEnabled: true })
  const writes = []
  t.mock.method(remote, 'fetchData', async (path, options) => {
    if (path === '/staff/products') return data()
    if (path.endsWith('/history?limit=15&offset=0')) return { movements: [] }
    writes.push([path, options.data])
    stock = 2
    throw Object.assign(new Error('库存已变化'), { status: 409 })
  })
  const p = page('inventory')
  p.onLoad(); await p.onShow()
  assert.equal(p.data.low, 1)
  await p.edit(dataset({ id: 'new' }))
  p.mode(dataset({ id: 'add' }))
  p.input({ detail: { value: '5' } })
  await p.save()
  assert.deepEqual(writes, [['/staff/inventory/new', { version: 7, tracked: true, quantity: 8 }]])
  assert.equal(p.data.rows[0].stock, 2)
  assert.equal(p.data.sheet, '')
  assert.equal(staffProducts({ products: [{ price: 1000, stock: 0 }] })[0].tracked, true)
})

test('owner shortcuts are inaccessible to couriers; granting ownership needs a matching code', () => {
  const urls = [], modals = []
  global.wx = { ...mockWx(), navigateTo: o => urls.push(o.url), showModal: o => modals.push(o) }
  const p = page('work')
  p.manage(dataset({ page: 'members' }))
  assert.equal(urls.length, 0)
  p.data.owner = true
  for (const id of ['members', 'goods', 'report', 'ledger', 'inventory']) p.manage(dataset({ page: id }))
  p.manage(dataset({ page: 'other' }))
  assert.equal(urls.length, 5)
  const member = page('member')
  member.onLoad({ code: 'TESTCLIENTAA' })
  member.data.member = displayMember({ code: member.code, role: 'customer', contactName: '小林', balance: 5000, settled: 0, joined: 0 })
  member.open(dataset({ action: 'role' }))
  member.role(dataset({ id: 'owner' }))
  member.save()
  assert.equal(modals.length, 0)
  member.input({ currentTarget: { dataset: { field: 'confirmCode' } }, detail: { value: member.code } })
  member.save()
  assert.equal(modals.length, 1)
  assert.match(modals[0].content, /权限/)
})

test('reports respect Shanghai day boundaries and highlight exactly the selected day', () => {
  const now = Date.parse('2026-12-31T16:01:00Z')
  assert.deepEqual(period('week', now), { from: '2026-12-26', to: '2027-01-01' })
  assert.equal(period('yesterday', now).from, '2026-12-31')
  const p = page('report')
  p.days = [{ date: '2026-12-31', orders: 2, sales: 0, visitors: 4 }, { date: '2027-01-01', orders: 4, sales: 4500, visitors: 0 }]
  const graph = p.graph('orders', 0)
  assert.deepEqual(graph.bars.map(b => [b.height, b.active]), [[50, true], [100, false]])
  assert.match(p.graph('sales', 1).focus, /¥45/)
  assert.equal(p.graph('visitors', 0).focus, '12-31　4 位访客')
  assert.deepEqual(p.graph('visitors', 1).bars.map(b => b.height), [100, 0])
})

test('anonymous-looking visitors have distinct labels and truthful local timestamps', () => {
  const base = { code: 'TESTCLIENTAA', role: 'customer', orderCount: 0, settled: 0, balance: 2000, joined: Date.parse('2026-12-31T16:01:00Z') }
  const m = displayMember({ ...base, lastVisit: base.joined + 60000 })
  assert.equal(m.label, '会员 NTAA')
  assert.equal(m.initial, '')
  assert.equal(m.joinedText, '2027-01-01 00:01')
  assert.equal(m.lastVisitText, '2027-01-01 00:02')
  assert.equal(m.balanceText, '20')
  assert.equal(m.lastText, '暂无订单')
  assert.equal(displayMember(base).lastVisitText, '暂无记录')
})
