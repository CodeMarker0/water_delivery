const assert = require('node:assert/strict')
const test = require('node:test')
const path = require('node:path')
const root = path.resolve(__dirname, '../miniprogram')
const tick = () => new Promise(resolve => setImmediate(resolve))
const event = dataset => ({ currentTarget: { dataset } })

function setup() {
  for (const file of Object.keys(require.cache)) if (file.startsWith(root + path.sep)) delete require.cache[file]
  const storage = new Map(), calls = [], pending = [], toasts = []
  let seq = 0
  global.wx = {
    getDeviceInfo: () => ({ platform: 'ios' }),
    getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
    getStorageSync: key => storage.get(key),
    setStorageSync: (key, value) => storage.set(key, value),
    removeStorageSync: key => storage.delete(key),
    showToast: opts => toasts.push(opts.title),
    login: opts => opts.success({ code: 'grant-' + (++seq) }),
    request(opts) {
      const url = new URL(opts.url)
      const name = url.pathname.slice(7)
      calls.push({ name, url, opts })
      const now = Date.now()
      if (name === '/catalog') return opts.success({ statusCode: 200, data: { orderingEnabled: true, now, rules: {}, products: [],
        slots: [{ id: String(now + 3600000), startsAt: now + 3600000, endsAt: now + 7200000 }] } })
      if (name === '/session') return opts.success({ statusCode: 200, data: { token: 'test-session-' + seq } })
      pending.push(opts)
    }
  }
  function reply(data, statusCode = 200) {
    const r = pending.shift()
    assert.ok(r, 'expected pending request')
    r.success({ statusCode, data })
  }
  function page(name) {
    let p
    global.Page = config => { p = { ...config, data: structuredClone(config.data), setData(patch) { Object.assign(this.data, patch) } } }
    require(root + '/pages/' + name + '/index')
    delete global.Page
    p.onLoad({})
    return p
  }
  return { storage, calls, pending, toasts, reply, page, remote: require(root + '/lib/remote') }
}

test('pairing never auto-confirms, rejects unrelated scans and requires fresh proof on sensitive operations', async () => {
  const { page, calls, reply, pending, toasts } = setup()
  const p = page('security')
  const showing = p.onShow()
  await tick()
  assert.equal(calls.at(-1).name, '/staff/security/events')
  reply({ events: [] })
  await showing
  wx.scanCode = opts => opts.success({ result: 'https://invalid.test' })
  p.scan()
  assert.equal(pending.length, 0)
  assert.equal(toasts.length, 1)
  wx.scanCode = opts => opts.success({ result: 'QY-WEB-1:ABCDEF234567' })
  p.scan()
  await tick()
  assert.equal(calls.at(-1).name, '/staff/web/inspect')
  assert.deepEqual(pending[0].data, { pair: 'ABCDEF234567' })
  reply({ login: true, summary: '登录网页', browser: 'Edge', expiresIn: 60 })
  await tick()
  assert.equal(p.data.preview.display, 'ABCD EF23 4567')
  assert.equal(pending.length, 0)
  const approving = p.decide(event({ choice: 'allow' }))
  await p.decide(event({ choice: 'allow' }))
  await tick()
  assert.equal(pending.length, 1)
  assert.equal(calls.at(-1).name, '/staff/web/decide')
  assert.equal(pending[0].header['X-WeChat-Confirm'], 'grant-2')
  assert.deepEqual(pending[0].data, { pair: 'ABCDEF234567', allow: true })
  reply({}, 204)
  await tick()
  reply({ events: [{ id: 1, actor: 'TESTOWNERABC', event: 'web_login', channel: 'web', createdAt: Date.now() }] })
  await approving
  assert.equal(p.data.preview, null)
  assert.equal(p.data.code, '')
  assert.equal(p.data.events[0].action, '网页登录成功')
  p.onUnload()
})

test('staff approval after 401 gets a different identity confirmation and customer reads never send one', async () => {
  const { remote, reply, pending } = setup()
  const old = remote.fetchData('/staff/orders/sample/approve', { method: 'POST' })
  await tick()
  assert.equal(pending[0].header['X-WeChat-Confirm'], 'grant-2')
  reply({}, 401)
  await tick()
  assert.equal(pending[0].header['X-WeChat-Confirm'], 'grant-4')
  reply({}, 200)
  await old
  const read = remote.fetchData('/orders')
  await tick()
  assert.equal(pending[0].header['X-WeChat-Confirm'], undefined)
  reply({ orders: [] })
  await read
})

test('sensitive member and ledger searches are sent as bodies without search text in URLs', async () => {
  const { page, calls, reply } = setup()
  for (const name of ['members', 'ledger']) {
    const p = page(name)
    p.setData({ q: '尾号1234', ref: '尾号1234' })
    const loading = p.onShow()
    await tick()
    const { url, opts } = calls.at(-1)
    assert.equal(opts.method, 'POST')
    assert.deepEqual(opts.data, { query: '尾号1234' })
    assert.ok(!decodeURIComponent(url.href).includes('尾号'))
    assert.equal(opts.header['X-WeChat-Confirm'], undefined)
    reply({ members: [], entries: [], total: 0 })
    await loading
  }
})

test('a lost order response survives page restart using only the opaque attempt ID', async () => {
  const { remote, calls, storage, pending, reply } = setup()
  const form = () => ({ data: { address: { id: 'private-address' }, items: { island: 1 }, bill: { total: '18', returns: 1 },
    slot: { id: 'soon' }, note: 'private-note' } })
  const lost = remote.submit(form())
  await tick()
  const before = pending.shift()
  before.fail()
  await assert.rejects(lost, /网络/)
  assert.equal(storage.size, 1)
  assert.deepEqual([...storage.values()], [before.header['Idempotency-Key']])
  const retry = remote.submit(form())
  await tick()
  assert.equal(calls.at(-1).name, '/orders/lookup')
  assert.equal(pending[0].header['Idempotency-Key'], before.header['Idempotency-Key'])
  reply({ id: 'prior' })
  await assert.rejects(retry, err => err.previous === 'prior')
  assert.equal(storage.size, 0)
  assert.equal(calls.filter(c => c.name === '/orders').length, 1)
})

test('only the owner can release a held order and customers can follow its status', () => {
  const { renderOrder } = require(root + '/lib/work')
  const { stages } = require(root + '/lib/order-view')
  const order = { state: 'review', extra: {}, lines: [], createdAt: Date.now(), address: {}, total: 1800, deposit: 0, slotId: 'soon', endsAt: Date.now() }
  assert.deepEqual(renderOrder(order, { code: 'test', role: 'courier' }).actions, [])
  assert.deepEqual(renderOrder(order, { role: 'owner' }).actions.map(a => a.key), ['cancel', 'approve'])
  assert.equal(stages.review.step, 1)
})

test('subscribe requires a tap and fresh WeChat proof for each accepted request, never for a refusal', async () => {
  const { page, calls, reply, pending } = setup()
  const p = page('work')
  p.setData({ ready: true, templateId: 'sample-template', member: { role: 'owner' } })
  const permissions = []
  let reloads = 0, modals = 0
  p.reload = async () => reloads++
  wx.showModal = () => modals++
  wx.requestSubscribeMessage = opts => permissions.push(opts)
  assert.equal(permissions.length, 0)
  p.subscribe()
  p.subscribe()
  assert.equal(permissions.length, 1)
  assert.deepEqual(permissions[0].tmplIds, ['sample-template'])
  await permissions[0].success({ 'sample-template': 'reject' })
  assert.equal(modals, 1)
  assert.equal(calls.length, 0)
  assert.equal(p.data.subscribing, false)
  p.subscribe()
  const accepted = permissions[1].success({ 'sample-template': 'accept' })
  await tick()
  assert.equal(calls.at(-1).name, '/staff/subscribe')
  assert.equal(pending[0].header['X-WeChat-Confirm'], 'grant-2')
  assert.deepEqual(pending[0].data, { templateId: 'sample-template', enabled: true })
  reply({},204)
  await accepted
  assert.equal(reloads, 1)
  assert.equal(p.data.subscribing, false)
})

test('foreground alerts are staff-only, drop stale responses and do not compete with workbench polling', async t => {
  setup()
  const api = require(root + '/lib/api')
  const alerts = require(root + '/lib/staff-alerts')
  let staff = false, send
  const updates = []
  const requests = []
  t.mock.method(api, 'staff', () => staff)
  t.mock.method(api, 'request', async path => {
    requests.push(path)
    return new Promise(resolve => { send = signals => resolve({ signals }) })
  })
  const unsubscribe = alerts.listen(out => updates.push(out))
  t.after(() => { alerts.stop(); unsubscribe() })
  const start = async () => { alerts.start(Promise.resolve(true)); await tick() }
  await start()
  assert.equal(requests.length, 0)
  staff = true
  await start()
  assert.deepEqual(requests, ['/staff/signals'])
  send([])
  await tick()
  alerts.stop()
  await start()
  const first = { kind: 'new', id: 'O1' }
  send([first])
  await tick()
  assert.deepEqual(updates, [{ kind: 'new', title: '有新的送水订单' }])
  alerts.work(true)
  await start()
  assert.equal(requests.length, 2)
  alerts.receive([first])
  alerts.assignedHere(first.id)
  alerts.receive([{ ...first, kind: 'assign' }])
  assert.equal(updates.length, 1)
  alerts.work(false)
  await start()
  alerts.stop()
  send([{ id: 'O2', kind: 'new' }])
  await tick()
  assert.equal(updates.length, 1)
  alerts.preview()
  assert.equal(updates.at(-1).kind, 'preview')
  assert.equal(requests.length, 3)
})
