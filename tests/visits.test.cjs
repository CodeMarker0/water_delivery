const test = require('node:test')
const assert = require('node:assert/strict')
const path = require('node:path')
const tick = () => new Promise(resolve => setImmediate(resolve))
const root = path.resolve(__dirname, '../miniprogram')

function environment({ phone = false, ordering = true, support = true, demo = false } = {}) {
  for (const key of Object.keys(require.cache)) if (key.startsWith(root + path.sep)) delete require.cache[key]
  const storage = new Map()
  const login = [], calls = [], alerts = [], phones = [], visits = [], backs = [], saved = []
  global.wx = {
    getDeviceInfo: () => ({ platform: 'ios' }),
    getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
    getStorageSync: key => storage.get(key),
    setStorageSync: (key, value) => storage.set(key, structuredClone(value)),
    removeStorageSync: key => storage.delete(key),
    showToast: options => alerts.push(options.title),
    showModal: options => alerts.push(options.title),
    navigateBack: options => backs.push(options),
    canIUse: name => name === 'button.open-type.getPhoneNumber' && support,
    login(options) { login.push(options) },
    request(options) {
      const { url, method, success, data, header } = options
      const name = new URL(url).pathname.slice('/api/v1'.length)
      calls.push(name)
      const now = Date.now()
      const reply = (body, statusCode = 200) => success({ data: body, statusCode })
      if (name === '/catalog') return reply({
        orderingEnabled: ordering, phoneEnabled: phone, now,
        products: [{ id: 'island', name: '测试水', category: '桶装水', price: 1800 }],
        rules: {}, slots: [{ id: String(now + 3600000), startsAt: now + 3600000, endsAt: now + 7200000 }]
      })
      if (name === '/session') {
        assert.deepEqual(data, { code: 'login' })
        return reply({ token: 'session' })
      }
      assert.equal(header.Authorization, 'Bearer session')
      if (name === '/visits') return visits.push(options)
      if (name === '/me/phone') return phones.push(options)
      if (name === '/referral') {
        assert.deepEqual(data, { token: 'a'.repeat(24) })
        return reply(null, 204)
      }
      if (name === '/addresses' && method === 'GET') return reply({ addresses: [] })
      if (name === '/addresses' && method === 'POST') {
        saved.push(data)
        return reply({ ...data, id: 'demo' }, 201)
      }
      assert.fail('unknown route ' + name)
    }
  }
  if (demo) delete wx.request
  let app
  global.App = config => { app = config }
  require(root + '/app')
  delete global.App
  function page(name) {
    let p
    global.Page = config => { p = { ...config, data: structuredClone(config.data), setData(patch) { Object.assign(this.data, patch) } } }
    const file = require.resolve(root + '/pages/' + name + '/index')
    delete require.cache[file]
    require(file)
    delete global.Page
    p.onLoad({})
    return p
  }
  const api = require(root + '/lib/api')
  const remote = require(root + '/lib/remote')
  const store = require(root + '/lib/store')
  const signin = async () => {
    const result = remote.visit()
    await tick()
    login.at(-1).success({ code: 'login' })
    assert.equal(await result, true)
  }
  return { app, page, login, calls, alerts, phones, visits, backs, saved, storage, api, remote, store, signin }
}

test('opening the storefront makes a member without blocking products or asking for a phone', async () => {
  const { app, page, login, calls, alerts, storage, remote, visits, api } = environment({ phone: true })
  app.onShow({ query: { invite: 'a'.repeat(24) } })
  const home = page('home')
  await home.onShow()
  await tick()
  assert.equal(home.data.ready, true)
  assert.equal(home.data.list[0].name, '测试水')
  assert.deepEqual(calls, ['/catalog'])
  assert.equal(login.length, 1)
  login[0].success({ code: 'login' })
  await tick()
  assert.equal(api.signedIn(), true)
  assert.deepEqual(calls, ['/catalog', '/session', '/referral', '/addresses'])
  assert.equal(storage.size, 0)
  app.onShow({})
  const concurrent = remote.visit()
  await tick()
  assert.equal(visits.length, 1)
  assert.equal(visits[0].method, 'POST')
  assert.equal(visits[0].data, undefined)
  visits[0].success({ statusCode: 204 })
  assert.equal(await concurrent, true)
  assert.equal(login.length, 1)
  assert.deepEqual(alerts, [])
})

test('catalog-only and demo openings never start a sign-in or expose phone access', async () => {
  for (const opts of [{ ordering: false, phone: true }, { demo: true }]) {
    const { app, page, login, calls, remote } = environment(opts)
    app.onShow()
    await page('home').onShow()
    await tick()
    assert.equal(await remote.visit(), false)
    assert.equal(login.length, 0)
    assert.deepEqual(calls, opts.demo ? [] : ['/catalog'])
    assert.equal(page('edit-address').data.canUsePhone, false)
  }
})

test('failed sign-in retries on next open, visit outage preserves session and 401 renews once', async () => {
  const { app, page, login, calls, api, alerts, remote, visits } = environment()
  app.onShow()
  const home = page('home')
  await home.onShow()
  await tick()
  login[0].fail()
  await tick()
  assert.equal(home.data.ready, true)
  assert.equal(api.signedIn(), false)
  await home.onShow()
  await tick()
  assert.equal(login.length, 2)
  login[1].success({ code: 'login' })
  await tick()
  const failed = remote.visit()
  await tick()
  visits[0].success({ statusCode: 503 })
  assert.equal(await failed, false)
  await remote.addresses()
  assert.equal(login.length, 2)
  const renewed = remote.visit()
  await tick()
  visits[1].success({ statusCode: 401 })
  await tick()
  login[2].success({ code: 'login' })
  await tick()
  visits[2].success({ statusCode: 204 })
  assert.equal(await renewed, true)
  assert.equal(calls.filter(p => p === '/session').length, 2)
  assert.deepEqual(alerts, [])
})

const field = (p, key, value) => p.field({ currentTarget: { dataset: { field: key } }, detail: { value } })
const grant = { detail: { code: 'phone-only', errMsg: 'getPhoneNumber:ok', encryptedData: 'ignore' } }
test('manual entry works without eligibility, support, or consent', async () => {
  for (const opts of [{}, { phone: true, support: false }, { phone: true }]) {
    const { signin, page, phones, saved, backs } = environment(opts)
    await signin()
    const p = page('edit-address')
    assert.equal(p.data.canUsePhone, !!opts.phone && opts.support !== false)
    await p.fillPhone(p.data.canUsePhone ? { detail: { errMsg: 'getPhoneNumber:fail user deny' } } : grant)
    assert.equal(phones.length, 0)
    for (const [key, value] of Object.entries({ name: '测试', phone: '13900000000', area: '演示小区', room: '1号楼' })) field(p, key, value)
    await p.save()
    assert.equal(saved[0].phone, '13900000000')
    assert.equal(backs.length, 1)
  }
})

test('only an explicit phone grant prefills a form and a late response cannot overwrite edits', async () => {
  const { signin, page, login, phones, saved, store, storage } = environment({ phone: true })
  await signin()
  const p = page('edit-address')
  let result = p.fillPhone(grant)
  await p.fillPhone(grant)
  await tick()
  assert.equal(phones.length, 1)
  assert.equal(phones[0].method, 'POST')
  assert.deepEqual(phones[0].data, { code: 'phone-only' })
  assert.equal(p.data.gettingPhone, true)
  phones[0].success({ statusCode: 200, data: { phone: '13800000000' } })
  await result
  assert.equal(login.length, 1)
  assert.equal(p.data.form.phone, '13800000000')
  assert.equal(store.read().addresses.length, 0)
  assert.equal(saved.length, 0)
  assert.equal(storage.size, 0)
  result = p.fillPhone(grant)
  await tick()
  field(p, 'phone', '13900000000')
  phones[1].success({ statusCode: 200, data: { phone: '13800000000' } })
  await result
  assert.equal(p.data.form.phone, '13900000000')
  result = p.fillPhone(grant)
  await tick()
  phones[2].fail()
  await result
  assert.equal(p.data.form.phone, '13900000000')
  assert.equal(p.data.gettingPhone, false)
  result = p.fillPhone(grant)
  await tick()
  p.onUnload()
  phones[3].success({ statusCode: 200, data: { phone: '13800000000' } })
  await result
  assert.equal(p.data.form.phone, '13900000000')
  assert.equal(saved.length, 0)
})
