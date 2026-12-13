const test = require('node:test')
const assert = require('node:assert/strict')
const { deliveryDays } = require('../miniprogram/lib/time')
const { acceptDelay } = require('../miniprogram/lib/rules')

const now = new Date(2026, 11, 13, 10, 15).getTime()
const request = { items: { island: 2 }, slot: deliveryDays(now)[0].slots[0], returns: 1, note: '请敲门' }

function freshStore() {
  let data
  global.wx = {
    getStorageSync() { return data },
    setStorageSync(key, value) { data = structuredClone(value) },
    showToast() {}
  }
  return reload()
}

function reload() {
  const file = require.resolve('../miniprogram/lib/store')
  delete require.cache[file]
  return require(file)
}

test('direct order, history and storage have independent snapshots', () => {
  const store = freshStore()
  store.updateCart('pure', 1)
  const order = store.submit(request, now)
  assert.equal(order.bill.total, '66')
  assert.equal(order.address.area, '云栖花园')
  assert.deepEqual(store.read().cart, { pure: 1 })
  store.putAddress({ ...store.currentAddress(), area: '已更改' }, true, true)
  const saved = reload()
  assert.equal(saved.currentAddress().area, '已更改')
  assert.equal(saved.getOrder(order.id, now).address.area, '云栖花园')
  assert.equal(saved.getOrder(order.id, now).note, '请敲门')
  assert.deepEqual(saved.read().cart, { pure: 1 })
})

test('submitting a cart clears it only if the entire write succeeds', () => {
  const store = freshStore()
  store.updateCart('island', 2)
  const previous = store.read()
  const write = wx.setStorageSync
  wx.setStorageSync = () => { throw new Error('Storage full') }
  assert.equal(store.submit({ ...request, fromCart: true }, now), null)
  assert.equal(store.read(), previous)
  wx.setStorageSync = write
  assert.ok(store.submit({ ...request, fromCart: true }, now))
  assert.deepEqual(store.read().cart, {})
  assert.equal(store.read().orders.length, previous.orders.length + 1)
  assert.deepEqual(reload().read().cart, {})
})

test('no address, missing slot or zero items cannot create an order', () => {
  const store = freshStore()
  assert.equal(store.submit({ ...request, slot: null }), null)
  assert.equal(store.submit({ ...request, items: {} }), null)
  store.selectAddress('a2')
  assert.equal(store.currentAddress().id, 'a2')
  store.removeAddress('a2')
  assert.equal(store.currentAddress().id, 'a1')
  store.removeAddress('a1')
  assert.equal(store.currentAddress(), null)
  assert.equal(store.submit(request), null)
  assert.equal(store.read().orders.length, 2)
  store.putAddress({ id: 'new', name: '林', phone: '13800000000', area: '小区', room: '101' }, false, true)
  assert.equal(store.currentAddress().id, 'new')
  assert.ok(store.submit(request, now))
})

test('immediate orders move from pending to delivery and may only finish once', () => {
  const store = freshStore()
  const { id } = store.submit(request, now)
  assert.equal(store.getOrder(id, now).status, 'pending')
  assert.equal(store.finish(id, 'done', now), false)
  assert.equal(store.getOrder(id, now + acceptDelay).status, 'delivering')
  assert.equal(store.finish(id, 'done', now + acceptDelay), true)
  assert.equal(store.getOrder(id).status, 'done')
  assert.equal(store.finish(id, 'cancelled'), false)
  assert.equal(store.getOrder('missing'), null)
})

test('reserved orders wait until their slot and cancellation stays final', () => {
  const store = freshStore()
  const slot = deliveryDays(now)[1].slots[0]
  const { id } = store.submit({ ...request, slot }, now)
  assert.equal(store.getOrder(id, now + acceptDelay).status, 'scheduled')
  assert.equal(store.getOrder(id, Number(slot.id)).status, 'delivering')
  assert.equal(store.finish(id, 'cancelled', now + acceptDelay), true)
  assert.equal(store.getOrder(id, Number(slot.id)).status, 'cancelled')
  assert.equal(store.finish(id, 'done', Number(slot.id)), false)
})
