const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const tick = () => new Promise(resolve => setImmediate(resolve))
const root = path.resolve(__dirname, '../miniprogram')
const me = (balance = 9800, role = 'customer') => ({
  member: { code: 'TESTMEMBER01', role, balance },
  coupons: [{ id: 'C', title: '新客礼券', minimum: 1000, amount: 500, expiresAt: Date.now() + 86400000 }],
  offer: { recharge: 10000, credit: 11000 }, paymentEnabled: true
})

function environment() {
  for (const key of Object.keys(require.cache)) {
    if (key.startsWith(root + path.sep)) delete require.cache[key]
  }
  const storage = new Map([['qingyu.use-local-api.v1', 'local']])
  const pending = []
  const modals = []
  global.wx = {
    getDeviceInfo: () => ({ platform: 'devtools' }),
    getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
    getStorageSync: key => storage.get(key),
    setStorageSync: (key, value) => storage.set(key, structuredClone(value)),
    showModal: options => modals.push(options),
    request(options) {
      const name = new URL(options.url).pathname.slice('/api/v1'.length)
      assert.equal(options.header['X-Wallet-View'], 'total')
      if (name === '/session') return options.success({ statusCode: 200, data: { token: 'session' } })
      pending.push({ name, options })
    }
  }
  const reply = (name, data, statusCode = 200, index = 0) => {
    const item = pending.filter(row => row.name === name)[index]
    assert.ok(item, 'missing pending request for ' + name)
    pending.splice(pending.indexOf(item), 1)
    item.options.success({ statusCode, data })
  }
  function page(name) {
    let p
    global.Page = config => {
      p = { ...config, data: structuredClone(config.data), patches: [],
        setData(patch) { this.patches.push(structuredClone(patch)); Object.assign(this.data, patch) } }
    }
    const file = require.resolve(root + '/pages/' + name + '/index')
    delete require.cache[file]
    require(file)
    delete global.Page
    return p
  }
  return { reply, pending, page, modals, storage, store: require('../miniprogram/lib/store'),
    api: require('../miniprogram/lib/api'), remote: require('../miniprogram/lib/remote') }
}

const address = { name: '小林', phone: '13800000000', id: 'a1' }

test('profile has a stable first frame and applies member, address and order responses independently', async () => {
  const { page, reply, storage, pending } = environment()
  const p = page('profile')
  assert.equal(p.data.showAssets, true)
  p.onLoad()
  assert.equal(p.data.identityPending, true)
  const run = p.onShow()
  assert.equal(p.data.balance, '')
  assert.equal(p.data.couponCount, null)
  await tick()
  reply('/me', me(0))
  await tick()
  assert.equal(pending.length, 2)
  assert.equal(p.data.balance, '0')
  assert.equal(p.data.couponCount, 1)
  assert.equal(p.data.identityPending, true)
  reply('/addresses', { addresses: [address] })
  await tick()
  assert.equal(p.data.name, '小林')
  assert.equal(p.data.count, 1)
  assert.equal(p.data.identityPending, false)
  reply('/orders', { orders: [], limit: 50 })
  await run
  assert.ok(!p.patches.some(patch => patch.showAssets === false))
  assert.ok(!JSON.stringify([...storage]).includes('TESTMEMBER01'))

  p.onHide()
  p.patches.length = 0
  const revisit = p.onShow()
  await tick()
  assert.equal(p.data.balance, '0')
  assert.equal(p.data.member.code, 'TESTMEMBER01')
  reply('/orders', {}, 503)
  reply('/addresses', { addresses: [address] })
  reply('/me', me(3527))
  await revisit
  assert.equal(p.data.balance, '35.27')
  assert.deepEqual(p.patches, [{ balance: '35.27' }])
  const newInstance = page('profile')
  newInstance.onLoad()
  assert.equal(newInstance.data.balance, '35.27')
  assert.equal(newInstance.data.couponCount, 1)
  const retry = newInstance.onShow()
  await tick()
  reply('/me', {}, 503)
  reply('/orders', {}, 503)
  reply('/addresses', {}, 503)
  await retry
  assert.equal(newInstance.data.balance, '35.27')
  assert.equal(newInstance.data.showAssets, true)
  assert.equal(newInstance.data.name, '小林')
})

test('out-of-order profile responses, reauthorization and environment changes cannot restore another role', async () => {
  const { page, reply, api, store } = environment()
  const p = page('profile')
  p.onLoad()
  const first = p.onShow()
  await tick()
  p.onHide()
  const latest = p.onShow()
  await tick()
  reply('/me', me(1200), 200, 1)
  reply('/addresses', { addresses: [] }, 200, 1)
  reply('/orders', { orders: [], limit: 50 }, 200, 1)
  await latest
  reply('/me', me(9800, 'owner'))
  reply('/addresses', { addresses: [address] })
  reply('/orders', { orders: [], limit: 50 })
  await first
  assert.equal(p.data.balance, '12')
  assert.equal(store.read().summary.member.role, 'customer')
  assert.equal(store.currentAddress(), null)
  const expired = p.onShow()
  await tick()
  reply('/orders', { orders: [], limit: 50 })
  reply('/addresses', { addresses: [] })
  reply('/me', {}, 401)
  await tick()
  reply('/me', {}, 401)
  await expired
  assert.equal(p.data.member, null)
  assert.equal(p.data.unavailable, true)
  assert.equal(p.data.showAssets, true)
  assert.equal(store.read().summary, null)
  await api.switchMode('demo')
  await p.onShow()
  assert.equal(p.data.showAssets, false)
  assert.equal(p.data.member, null)
  assert.equal(p.data.name, store.profile.name)
})

test('cold errors leave a retry target, including a slow address failure before the wallet responds', async () => {
  const { page, reply } = environment()
  const p = page('profile')
  p.onLoad()
  const run = p.onShow()
  await tick()
  reply('/addresses', {}, 503)
  await tick()
  reply('/me', {}, 503)
  reply('/orders', { orders: [], limit: 50 })
  await run
  assert.equal(p.data.identityPending, false)
  assert.equal(p.data.unavailable, true)
  assert.equal(p.data.showAssets, true)
  assert.equal(p.data.balance, '')
  p.copyCode()
  await tick()
  reply('/addresses', { addresses: [] })
  reply('/orders', { orders: [], limit: 50 })
  reply('/me', me(1800, 'courier'))
  await tick()
  assert.equal(p.data.unavailable, false)
  assert.equal(p.data.balance, '18')
  assert.equal(p.data.member.role, 'courier')
})

test('wallet carries the cached amount into the card and renders one net change per transaction', async () => {
  const { page, reply, remote, modals } = environment()
  const load = remote.me()
  await tick()
  reply('/me', me())
  await load
  const p = page('wallet')
  p.onLoad({ tab: 'balance' })
  assert.equal(p.data.balance, '98')
  const run = p.onShow()
  await tick()
  reply('/me', me())
  reply('/wallet/entries', { entries: [
    { id: 1, kind: 'spend', amount: -1200, balance: 9800, createdAt: Date.now() },
    { id: 2, kind: 'recharge', amount: 11000, balance: 11000, createdAt: Date.now() - 3600000 }
  ] })
  await run
  assert.deepEqual(p.data.entries.map(e => [e.amount, e.balance]), [['−12', '98'], ['+110', '110']])
  assert.equal(p.data.balance, '98')
  p.recharge()
  assert.match(modals[0].title, /100/)
  assert.match(modals[0].content, /110/)
  assert.doesNotMatch(JSON.stringify([p.data, modals]), /principal|gift|bonus|赠金|本金|另赠/)
  for (const name of ['profile', 'wallet', 'checkout', 'detail']) {
    const template = fs.readFileSync(path.join(root, 'pages', name, 'index.wxml'), 'utf8')
    assert.doesNotMatch(template, /principal|gift|bonus|赠金|本金|另赠/)
  }
})

test('changing returns or disabling the wallet invalidates delayed deposit quotes and prevents premature checkout', async () => {
  const { page, reply, pending } = environment()
  const p = page('checkout')
  p.onLoad({ buy: 'island', qty: '1' })
  p.account = me(2800)
  p.data.address = address
  p.data.slot = { id: 'soon' }
  p.data.couponId = 'C'
  const toggle = value => p.toggleWallet({ detail: { value } })
  const adjust = delta => p.adjust({ currentTarget: { dataset: { id: 'returns', delta } } })
  await toggle(true)
  assert.equal(p.data.bill.walletCents, 1300)
  assert.equal(pending.length, 0)
  const first = adjust(-1)
  assert.ok(p.data.bill.needsQuote)
  await p.submit()
  await tick()
  assert.deepEqual(pending.map(row => row.name), ['/orders/quote'])
  await adjust(1)
  const quote = { total: 4300, subtotal: 1800, returns: 0, extra: { discount: 500, walletPaid: 2300, cashDue: 2000 } }
  reply('/orders/quote', quote)
  await first
  assert.equal(p.data.bill.walletCents, 1300)
  assert.equal(p.data.bill.returns, 1)
  const failing = adjust(-1)
  await tick()
  reply('/orders/quote', { message: '网络失败' }, 503)
  await failing
  assert.ok(p.data.quoteError)
  await p.submit()
  assert.equal(pending.length, 0)
  await toggle(false)
  assert.equal(p.data.bill.cashDue, '43')
  assert.equal(p.data.quoteError, '')
  const retry = toggle(true)
  await tick()
  reply('/orders/quote', quote)
  await retry
  assert.equal(p.data.bill.walletCents, 2300)
  assert.equal(p.data.bill.cashDue, '20')
  assert.equal(p.data.bill.depositLimited, true)
})
