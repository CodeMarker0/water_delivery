const fs = require('node:fs')
const path = require('node:path')
const assert = require('node:assert/strict')
const test = require('node:test')
const project = require('../project.config.json')
const root = path.resolve(__dirname, '..', project.miniprogramRoot)
const app = require(path.join(root, 'app.json'))
const { products, covers } = require('../miniprogram/lib/catalog')
const store = require('../miniprogram/lib/store')

function instance(route) {
  const file = path.join(root, route + '.js')
  let result
  global.Page = config => {
    result = { ...config, data: structuredClone(config.data), setData(data) { Object.assign(this.data, data) } }
  }
  delete require.cache[file]
  require(file)
  return result
}

test('native pages register and link to local images, templates and event handlers', () => {
  assert.equal(project.compileType, 'miniprogram')
  assert.equal(app.pages[0], 'pages/home/index')
  for (const route of app.pages) {
    const base = path.join(root, route)
    const page = instance(route)
    assert.ok(page, route)
    JSON.parse(fs.readFileSync(base + '.json', 'utf8'))
    assert.ok(fs.existsSync(base + '.wxss'))
    const wxml = fs.readFileSync(base + '.wxml', 'utf8')
    for (const [, link] of wxml.matchAll(/<import src="([^"]+)"/g)) {
      assert.ok(fs.existsSync(path.resolve(path.dirname(base), link)), link)
    }
    for (const [, name] of wxml.matchAll(/\b(?:bind|catch)\w+="(\w+)"/g)) {
      assert.equal(typeof page[name], 'function', route + ' ' + name)
    }
    for (const [, img] of wxml.matchAll(/src="(\/assets\/[\w./-]+)"/g)) {
      assert.ok(fs.existsSync(path.join(root, img)), img)
    }
    if (route === 'pages/profile/index') {
      for (const item of page.data.items) assert.ok(fs.existsSync(path.join(root, 'assets/icons', item.icon + '.png')))
    }
  }
  for (const item of [...products, ...covers]) assert.ok(fs.existsSync(path.join(root, item.image)))
  for (const tab of app.tabBar.list) {
    assert.ok(app.pages.includes(tab.pagePath))
    for (const file of [tab.iconPath, tab.selectedIconPath]) {
      const png = fs.readFileSync(path.join(root, file))
      assert.equal(png.toString('ascii', 1, 4), 'PNG')
      assert.equal(png.readUInt32BE(16), png.readUInt32BE(20))
    }
  }
})

test('home rotates multiple covers every five seconds and handles a shrinking catalog', t => {
  const catalog = require('../miniprogram/lib/catalog')
  t.after(() => catalog.resetProducts())
  global.wx = {
    getStorageSync() {}, setStorageSync() {},
    getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
    getMenuButtonBoundingClientRect: () => ({ top: 53, left: 297, height: 32 })
  }
  const home = instance('pages/home/index')
  const wxml = fs.readFileSync(path.join(root, 'pages/home/index.wxml'), 'utf8')
  const swiper = wxml.match(/<swiper\s[^>]*>/)[0]
  assert.match(swiper, /interval="5000"/)
  assert.match(swiper, /autoplay="[^"]*multipleCovers/)
  home.onLoad()
  home.onShow()
  assert.ok(home.data.pageVisible && home.data.multipleCovers)
  home.changeSlide({ detail: { current: 1, source: 'autoplay' } })
  assert.equal(home.data.slide, 1)
  home.jumpSlide({ currentTarget: { dataset: { index: '2' } } })
  home.onHide()
  assert.equal(home.data.pageVisible, false)
  home.onShow()
  assert.equal(home.data.slide, 2)

  catalog.applyProducts([catalog.product(covers[0].id)], {})
  home.onShow()
  assert.equal(home.data.hasCovers, true)
  assert.equal(home.data.multipleCovers, false)
  assert.equal(home.data.slide, 0)
  home.changeSlide({ detail: { current: 2, source: 'autoplay' } })
  assert.equal(home.data.slide, 0)
  catalog.applyProducts([], {})
  home.onShow()
  assert.equal(home.data.hasCovers, false)
  assert.equal(home.data.multipleCovers, false)
  assert.equal(home.data.slide, 0)
})

test('home to direct checkout preserves the bag, clamps returns and prevents duplicate submits', () => {
  const routes = []
  global.wx = {
    getStorageSync() {}, setStorageSync() {}, hideTabBar() {}, showTabBar() {},
    getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
    getMenuButtonBoundingClientRect: () => ({ top: 53, left: 297, height: 32 }),
    navigateTo: ({ url }) => routes.push(url),
    redirectTo: ({ url }) => routes.push(url)
  }
  const event = (id, delta) => ({ currentTarget: { dataset: { id, delta } } })
  const home = instance('pages/home/index')
  home.onLoad()
  home.onShow()
  assert.equal(home.data.nav.total, 91)
  home.adjust(event('pure', 1))
  home.buyNow(event('island'))
  assert.match(routes[0], /checkout\/index\?buy=island&qty=1$/)
  const checkout = instance('pages/checkout/index')
  checkout.onLoad({ buy: 'island', qty: '1' })
  checkout.onShow()
  assert.equal(checkout.data.bill.total, '18')
  assert.equal(checkout.data.bill.returns, 1)
  checkout.adjust(event('island', 1))
  assert.equal(checkout.data.bill.returns, 2)
  assert.equal(checkout.data.bill.total, '36')
  checkout.adjust(event('returns', -1))
  assert.equal(checkout.data.bill.total, '66')
  checkout.adjust(event('island', 1))
  assert.equal(checkout.data.bill.returns, 1)
  checkout.adjust(event('island', -1))
  checkout.adjust(event('island', -1))
  assert.equal(checkout.data.bill.returns, 1)
  assert.equal(checkout.data.bill.total, '18')
  const before = store.read().orders.length
  checkout.submit()
  checkout.submit()
  assert.match(routes[1], /detail\/index\?id=QY\d+&new=1$/)
  assert.equal(routes.length, 2)
  assert.equal(store.read().orders.length, before + 1)
  assert.deepEqual(store.read().cart, { pure: 1 })
})

test('repeated address selection preserves the checkout quantity, deposit and chosen slot', () => {
  const stack = []
  global.getCurrentPages = () => stack
  global.wx = {
    getStorageSync() {}, setStorageSync() {},
    getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
    getMenuButtonBoundingClientRect: () => ({ top: 51, left: 296, height: 32 }),
    navigateTo({ url }) {
      assert.equal(url, '/pages/address/index?pick=1')
      const picker = instance('pages/address/index')
      stack.push(picker)
      picker.onLoad({ pick: '1' })
      picker.onShow()
    },
    navigateBack() {
      stack.pop()
      stack.at(-1).onShow()
    }
  }
  const event = (id, delta) => ({ currentTarget: { dataset: { id, delta } } })
  const home = instance('pages/home/index')
  stack.push(home)
  home.onLoad()
  home.onShow()
  for (const id of ['a2', 'a1']) {
    home.chooseAddress()
    stack.at(-1).select(event(id))
    assert.equal(home.data.address.id, id)
    assert.equal(stack.length, 1)
  }
  const checkout = instance('pages/checkout/index')
  stack.push(checkout)
  checkout.onLoad({ buy: 'island', qty: '2' })
  checkout.onShow()
  checkout.adjust(event('returns', -1))
  const slot = checkout.data.days.at(-1).slots[1]
  checkout.changeSlot(event(slot.id))
  for (const id of ['a2', 'a1']) {
    checkout.chooseAddress()
    stack.at(-1).select(event(id))
    assert.equal(checkout.data.address.id, id)
    assert.equal(checkout.data.bill.total, '66')
    assert.equal(checkout.data.bill.returns, 1)
    assert.equal(checkout.data.slot.id, slot.id)
    assert.equal(stack.length, 2)
  }
})

test('reordering defaults to exchanging every returnable barrel, regardless of the last order', () => {
  let target = ''
  global.wx = {
    getStorageSync() {}, setStorageSync() {},
    getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
    showModal: ({ success }) => success({ confirm: true }),
    navigateTo: ({ url }) => { target = url }
  }
  const order = store.submit({
    items: { island: 2 }, slot: { id: 'soon' }, returns: 1, note: '上次的备注'
  }, Date.now() - 60000)
  const detail = instance('pages/detail/index')
  detail.onLoad({ id: order.id })
  detail.onShow()
  assert.equal(detail.data.order.status, 'delivering')
  detail.receive()
  assert.equal(detail.data.order.status, 'done')
  detail.again({ currentTarget: { dataset: { id: order.id } } })
  assert.equal(target, '/pages/checkout/index?again=' + order.id)
  const checkout = instance('pages/checkout/index')
  checkout.onLoad({ again: order.id })
  checkout.onShow()
  assert.equal(checkout.data.bill.count, 2)
  assert.equal(checkout.data.note, '')
  assert.equal(checkout.data.bill.returns, 2)
  assert.equal(checkout.data.bill.total, '36')
})
