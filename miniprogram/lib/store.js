const catalog = require('./catalog')
const { summarize, step } = catalog
const { stamp, deliveryLabel } = require('./time')
const { acceptDelay } = require('./rules')
const api = require('./api')

const storageKey = 'qingyu.demo.v1'
const profile = { name: '林小满', phone: '13800006218' }
let cache
let activeAddress
let source

function initials(now) {
  const addresses = [
    { id: 'a1', name: profile.name, phone: profile.phone, area: '云栖花园', room: '3 幢 1 单元 602 室', tag: '家' },
    { id: 'a2', name: profile.name, phone: profile.phone, area: '湖滨中心', room: 'B 座 1208 室', tag: '公司' }
  ]
  const past = (days, hour, minute, items, returns, addr) => {
    const date = new Date(now)
    date.setDate(date.getDate() - days)
    date.setHours(hour, minute, 0, 0)
    const createdAt = date.getTime()
    return {
      id: 'QY' + createdAt, createdAt, address: addresses[addr], items,
      bill: summarize(items, returns), slot: { id: 'soon' }, note: '',
      state: 'done', finishedAt: createdAt + 25 * 60000
    }
  }
  return {
    addresses, cart: {}, orders: [
      past(3, 10, 18, { island: 1 }, 1, 0),
      past(9, 14, 32, { pure: 2 }, 0, 1)
    ]
  }
}

function read() {
  const host = api.origin()
  if (!cache || host !== source) {
    source = host
    activeAddress = undefined
    cache = host
      ? { cart: wx.getStorageSync('qingyu.cart.' + host) || {}, orders: [], addresses: [] }
      : wx.getStorageSync(storageKey) || initials(Date.now())
  }
  return cache
}

function forgetAccount() {
  const state = read()
  if (!source) return
  activeAddress = undefined
  Object.assign(state, { addresses: [], addressesLoaded: false, orders: [], hasMore: false, summary: null })
}

function save(update) {
  const next = { ...read(), ...update }
  try {
    if (source) wx.setStorageSync('qingyu.cart.' + source, next.cart)
    else wx.setStorageSync(storageKey, next)
    cache = next
    return true
  } catch (err) {
    wx.showToast({ title: '本地保存失败，请重试', icon: 'none' })
    return false
  }
}

function mask(phone) {
  return phone.slice(0, 3) + ' **** ' + phone.slice(-4)
}

function currentAddress() {
  const { addresses } = read()
  const address = addresses.find(item => item.id === activeAddress) || addresses[0]
  return address ? { ...address, masked: mask(address.phone) } : null
}

function selectAddress(id) { activeAddress = id }

function putAddress(address, isDefault, select) {
  const addresses = read().addresses.slice()
  const idx = addresses.findIndex(a => a.id === address.id)
  if (idx >= 0) addresses.splice(idx, 1)
  if (isDefault || !addresses.length) addresses.unshift(address)
  else if (idx > 0) addresses.splice(idx, 0, address)
  else addresses.push(address)
  const saved = save({ addresses })
  if (saved && (select || isDefault)) selectAddress(address.id)
  return saved
}

function removeAddress(id) {
  return save({ addresses: read().addresses.filter(a => a.id !== id) })
}

function updateCart(id, delta) {
  const cart = read().cart
  const limit = catalog.limitFor(id)
  if (delta > 0 && (cart[id] || 0) + delta > limit) {
    wx.showToast({ title: limit < catalog.limit ? catalog.stockMessage(catalog.product(id)) : '每种商品最多 ' + limit + ' 件', icon: 'none' })
    return false
  }
  return save({ cart: step(cart, id, delta) })
}

function emptyCart() { return save({ cart: {} }) }

function submit({ items, slot, returns, note, fromCart }, createdAt = Date.now()) {
  const address = currentAddress()
  const bill = summarize(items, returns)
  if (!address || !bill.count || !slot) return null
  const order = {
    id: 'QY' + createdAt, createdAt, address, items, bill, slot, note,
    state: 'pending'
  }
  // Save order and cart together. Direct purchase never changes an existing cart.
  const update = { orders: [order, ...read().orders] }
  if (fromCart) update.cart = {}
  return save(update) ? order : null
}

const labels = { review: '待核实', pending: '待接单', accepted: '已接单', scheduled: '已预约', delivering: '配送中', done: '已完成', cancelled: '已取消' }

function present(order, now = Date.now()) {
  let status = order.state
  if (!order.online && status === 'pending' && now - order.createdAt >= acceptDelay) {
    status = order.slot.id !== 'soon' && now < Number(order.slot.id) ? 'scheduled' : 'delivering'
  }
  return {
    ...order, status, statusText: labels[status], time: stamp(order.createdAt),
    active: status !== 'cancelled' && status !== 'done',
    delivery: order.deliveryText || deliveryLabel(order.slot, order.createdAt),
    masked: mask(order.address.phone),
    completed: order.finishedAt ? stamp(order.finishedAt) : ''
  }
}

function getOrder(id, now) {
  const order = read().orders.find(o => o.id === id)
  return order ? present(order, now) : null
}

function finish(id, next, now = Date.now()) {
  const order = getOrder(id, now)
  if (!order || !order.active) return false
  if (next === 'done' && order.status !== 'delivering') return false
  if (next !== 'done' && next !== 'cancelled') return false
  return save({
    orders: read().orders.map(item => item.id === id ? { ...item, state: next, finishedAt: now } : item)
  })
}

module.exports = {
  read, forgetAccount, profile, currentAddress, selectAddress, putAddress, removeAddress, mask,
  updateCart, emptyCart, submit, present, getOrder, finish
}
