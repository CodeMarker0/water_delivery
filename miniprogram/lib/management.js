const api = require('./api')
const catalog = require('./catalog')
const { stamp } = require('./benefits')

const roles = { owner: '老板', courier: '送水工', customer: '顾客' }
const status = { review: '待核实', pending: '待接单', accepted: '已接单', scheduled: '已预约', delivering: '配送中', done: '已送达', cancelled: '已取消' }
const kinds = {
  auto_accept: '自动接单', claim: '认领配送', destination: '配送补点', dispatch_settings: '接单设置',
  approve: '核实通过', suspend: '紧急停权', resume: '恢复权限', revoke: '撤销会话',
  place: '提交订单', accept: '接单', assign: '指派配送', dispatch: '开始配送', complete: '送达', receive: '确认收货',
  collect: '到付收款', sale: '订单结清', cancel: '取消订单', spend: '余额抵扣', refund: '余额退回', recharge: '微信充值',
  role: '调整身份', member: '会员管理', product_create: '新增商品', product_edit: '编辑商品', list: '上架', delist: '下架',
  coupon: '发放优惠券', offer: '更新活动', redeem: '优惠券抵扣', restore: '退回优惠券', stock: '调整库存', inventory: '库存开关'
}

function staffProducts(data) {
  const origin = api.origin()
  const base = /^[a-f0-9]{32}$/.test(data.assetVersion) ? origin + '/assets/' + data.assetVersion : ''
  return data.products.map(p => ({
    ...p, ...catalog.photoSources(p, base, origin, data.imageStorage), amount: catalog.money(p.price),
    tracked: Number.isInteger(p.stock), stockVersion: p.stockVersion || 0,
    soldOut: p.stock === 0, low: p.stock > 0 && p.stock <= 5
  }))
}

function displayMember(m) {
  const name = m.name || m.contactName || m.remark || ''
  const label = name || '会员 ' + m.code.slice(-4)
  const lastVisitText = m.lastVisit ? stamp(m.lastVisit) : '暂无记录'
  const visitHint = m.lastVisit ? (lastVisitText.slice(0, 10) === stamp(Date.now()).slice(0, 10)
    ? '今天 ' + lastVisitText.slice(11) : lastVisitText.slice(5)) : '暂无记录'
  return { ...m, label, initial: Array.from(name)[0] || '', roleLabel: roles[m.role], balanceText: catalog.money(m.balance),
    joinedText: m.joined ? stamp(m.joined) : '暂无记录', lastVisitText, visitHint, settledText: catalog.money(m.settled),
    lastText: m.lastOrder ? stamp(m.lastOrder) : '暂无订单' }
}

function period(id, now = Date.now()) {
  const date = daysAgo => stamp(now - 86400000 * daysAgo).slice(0, 10)
  if (id === 'yesterday') return { from: date(1), to: date(1) }
  if (id === 'month') return { from: date(0).slice(0, 8) + '01', to: date(0) }
  return { from: date(id === 'week' ? 6 : (id === '30' ? 29 : 0)), to: date(0) }
}

function displayEntry(row) {
  const title = kinds[row.kind] || row.kind
  const amount = row.amount ? (row.amount < 0 ? '−' : '') + '¥' + catalog.money(Math.abs(row.amount)) : ''
  return { ...row, title, amount, time: stamp(row.createdAt).slice(5), note: (row.note || '').replace(/customer|owner|courier/g, key => roles[key]) }
}

module.exports = { roles, status, staffProducts, displayMember, period, displayEntry }
