const api = require('./api')
const catalog = require('./catalog')
const store = require('./store')
const share = require('./share')
const { serverDays, serverDelivery } = require('./time')

const enabled = () => !!api.origin()
let catalogRequest
let catalogHost
let orderingEnabled
let allowPhone = false
let center
const mapCenter = () => catalogHost === api.origin() ? center : null
function setCenter(value) { center = value || null }
let visitRequest
let listVersion = 0
let addressVersion = 0
let memberVersion = 0

const catalogOnly = () => enabled() && catalogHost === api.origin() && orderingEnabled === false
const phoneEnabled = () => api.mode() === 'production' && catalogHost === api.origin() && orderingEnabled && allowPhone

function forgetAccount() {
  ++memberVersion
  ++addressVersion
  ++listVersion
  store.forgetAccount()
  share.setMember('')
}

async function canOrder() {
  if (api.mode() === 'production' && catalogHost !== api.origin()) await loadCatalog()
  return !catalogOnly()
}

// Cold launch creates the member during /session. Foregrounding an already
// logged-in app only needs a visit timestamp. Neither gates the storefront.
function visit(foreground = true) {
  const host = api.origin()
  if (!host) return Promise.resolve(false)
  if (!foreground && api.signedIn()) return Promise.resolve(true)
  if (visitRequest && visitRequest.host === host) return visitRequest.promise
  const promise = canOrder().then(async allowed => {
    if (!allowed || api.origin() !== host) return false
    if (api.signedIn()) await fetchData('/visits', { method: 'POST' })
    else await api.signIn()
    if (api.origin() !== host) return false
    try { await share.attribute(fetchData) } catch {}
    return true
  }).catch(() => false).finally(() => {
    if (visitRequest && visitRequest.promise === promise) visitRequest = null
  })
  visitRequest = { host, promise }
  return promise
}

// Sessions and demo data never share a store. Ignore responses from a previous mode.
async function fetchData(path, options) {
  const host = api.origin()
  if (path !== '/catalog' && !(await canOrder())) throw new Error('暂未开放下单')
  if (api.origin() !== host) throw new Error('数据源已切换')
  let response
  try {
    response = await api.request(path, options)
  } catch (error) {
    if (host === api.origin() && error.status === 401) forgetAccount()
    throw error
  }
  if (api.origin() !== host) throw new Error('数据源已切换')
  return response
}

function loadCatalog() {
  const host = api.origin()
  if (catalogRequest && catalogRequest.host === host) return catalogRequest.promise
  const promise = fetchData('/catalog', { publicAccess: true }).then(data => {
    if (host !== api.origin()) throw new Error('数据源已切换')
    const days = serverDays(data)
    const version = data.assetVersion
    const base = /^https:\/\//.test(host) && /^[a-f0-9]{32}$/.test(version)
      ? host + '/assets/' + version : ''
    catalog.applyProducts(data.products, data.rules, base, host, data.imageStorage)
    catalogHost = host
    orderingEnabled = data.orderingEnabled !== false
    allowPhone = data.phoneEnabled === true
    setCenter(data.mapCenter)
    if (!orderingEnabled) forgetAccount()
    return days
  }).finally(() => {
    if (catalogRequest && catalogRequest.promise === promise) catalogRequest = null
  })
  catalogRequest = { host, promise }
  return promise
}

async function addresses() {
  const version = ++addressVersion
  const data = await fetchData('/addresses')
  if (version !== addressVersion) return
  Object.assign(store.read(), { addresses: data.addresses, addressesLoaded: true })
}

async function me() {
  const version = ++memberVersion
  const info = await fetchData('/me')
  if (!Number.isSafeInteger(info.member.balance) || info.member.balance < 0) throw new Error('余额暂时不可用，请稍后重试')
  if (version === memberVersion) {
    // The current service's in-memory store is discarded on a source change.
    // Never persist account details, or use this display snapshot to charge an order.
    const { code, role, balance } = info.member
    const state = store.read()
    const prior = state.summary && state.summary.member
    const member = prior && prior.code === code && prior.role === role ? prior : { code, role }
    state.summary = { member, balance: catalog.money(balance), couponCount: info.coupons.length }
    share.setMember(info.referral)
  }
  // A linked invitation is optional and must never break ordinary checkout.
  try { await share.attribute(fetchData) } catch {}
  return info
}

async function putAddress(id, contact, isDefault, pick) {
  const path = '/addresses' + (id ? '/' + encodeURIComponent(id) : '')
  const address = await fetchData(path, {
    method: id ? 'PUT' : 'POST', data: { ...contact, isDefault }
  })
  ++addressVersion
  const state = store.read()
  const others = state.addresses.filter(a => a.id !== address.id)
  if (address.isDefault) others.unshift(address)
  else others.push(address)
  state.addresses = others
  if (pick || address.isDefault) store.selectAddress(address.id)
}

async function deleteAddress(id) {
  await fetchData('/addresses/' + encodeURIComponent(id), { method: 'DELETE' })
  ++addressVersion
  const state = store.read()
  state.addresses = state.addresses.filter(item => item.id !== id)
}

function receipt(data) {
  const extra = data.extra || {}
  const due = extra.cashDue === undefined ? data.total : extra.cashDue
  const walletPaid = extra.walletPaid === undefined ? data.total - due : extra.walletPaid
  const items = {}
  let count = 0
  let barrels = 0
  const lines = data.lines.map(line => {
    items[line.id] = line.qty
    count += line.qty
    if (line.returnable) barrels += line.qty
    const p = catalog.product(line.id) || {}
    return {
      ...line, image: p.originImage || p.image || catalog.imageFor(line.id),
      amount: catalog.money(line.price), lineAmount: catalog.money(line.price * line.qty)
    }
  })
  return {
    id: data.id, createdAt: data.createdAt, updatedAt: data.updatedAt, finishedAt: data.finishedAt,
    state: data.state, note: data.note, address: data.address, online: true,
    deliveryText: serverDelivery(data), items,
    bill: {
      lines, count, barrels, returns: data.returns, subtotal: catalog.money(data.subtotal),
      deposit: catalog.money(data.deposit), total: catalog.money(data.total),
      discount: catalog.money(extra.discount || 0), walletPaid: catalog.money(walletPaid),
      cashDue: catalog.money(due), collected: !!extra.collectedAt,
      method: due ? (walletPaid ? '余额及货到付款' : '货到付款') : (walletPaid ? '余额支付' : '无需付款')
    }
  }
}

function remember(data) {
  const order = receipt(data)
  const state = store.read()
  const prev = state.orders.find(o => o.id === order.id)
  if (prev && (prev.updatedAt > order.updatedAt ||
    (['done', 'cancelled'].includes(prev.state) && order.state !== prev.state))) return prev
  listVersion++
  state.orders = [order, ...state.orders.filter(o => o.id !== order.id)].sort((a, b) => b.createdAt - a.createdAt)
  return order
}

async function orders(offset = 0) {
  const version = ++listVersion
  const data = await fetchData('/orders?limit=50&offset=' + offset)
  if (version !== listVersion) return
  const state = store.read()
  const rows = data.orders.map(receipt)
  const existing = offset ? state.orders : []
  state.orders = existing.concat(rows.filter(o => !existing.some(old => old.id === o.id)))
  state.hasMore = data.orders.length === data.limit
}

async function detail(id) {
  return remember(await fetchData('/orders/' + encodeURIComponent(id)))
}

async function finish(id, action) {
  const order = remember(await fetchData('/orders/' + encodeURIComponent(id) + '/' + action, { method: 'POST' }))
  if (action === 'cancel') refreshBenefits(order)
  return order
}

function refreshBenefits(order) {
  if (order.bill.walletPaid !== '0' || order.bill.discount !== '0') me().catch(() => {})
}

function attemptKey() {
  return Date.now().toString(36) + '-' + Math.random().toString(36).slice(2) + Math.random().toString(36).slice(2)
}

async function submit(page) {
  const { address, items, bill, note, slot, fromCart } = page.data
  const data = {
    addressId: address.id, items, returns: bill.returns, slotId: slot.id, note,
    expectedTotal: Math.round(Number(bill.total) * 100)
  }
  if (bill.couponId) data.couponId = bill.couponId
  if (page.data.useWallet) {
    data.useWallet = true
    data.expectedWallet = bill.walletCents || 0
  }
  // If the response was lost, retrying an unchanged checkout reuses the same key.
  const signature = JSON.stringify(data)
  const marker = 'qingyu.checkout.' + api.origin()
  if (!page.attempt || page.attempt.signature !== signature) {
    let last
    try { last = wx.getStorageSync(marker) } catch {}
    if (typeof last === 'string' && /^[a-z0-9_-]{16,64}$/.test(last)) {
      try {
        const previous = await fetchData('/orders/lookup', { method: 'POST', key: last })
        if (!previous || !previous.id) throw new Error('请先查看订单记录')
        const recovered = new Error('已找到上次提交的订单')
        recovered.previous = previous.id
        try { wx.removeStorageSync(marker) } catch {}
        throw recovered
      } catch (err) {
        if (err.status !== 404) throw err
      }
    } else last = ''
    page.attempt = { key: last || attemptKey(), signature }
  }
  // The marker contains no delivery, billing or identity data.
  const key = page.attempt.key
  try { wx.setStorageSync(marker, key) } catch {}
  const clear = () => {
    try { if (wx.getStorageSync(marker) === key) wx.removeStorageSync(marker) } catch {}
  }
  let confirmed
  try {
    confirmed = await fetchData('/orders', { method: 'POST', data, key })
    clear()
  } catch (error) {
    if (error.status >= 400 && error.status < 500 && error.status !== 408 && error.status !== 429) {
      if (error.code !== 'key_reused') clear()
      page.attempt = null
    }
    throw error
  }
  const order = remember(confirmed)
  refreshBenefits(order)
  if (fromCart) store.emptyCart()
  return order
}

module.exports = { mapCenter, setCenter, enabled, catalogOnly, canOrder, loadCatalog, visit, phoneEnabled, addresses, putAddress, deleteAddress, orders, detail, finish, submit,
  me, fetchData, attemptKey }
