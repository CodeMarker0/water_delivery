const { money } = require('./catalog')
const { stamp } = require('./benefits')
const { serverDelivery } = require('./time')

const states = { review: '待核实', pending: '待接单', accepted: '已接单', scheduled: '已预约', delivering: '配送中', done: '已送达', cancelled: '已取消' }
function renderOrder(order, member) {
  const x = order.extra || {}
  const owner = member.role === 'owner'
  const mine = x.courier === member.code
  const autoPool = x.acceptedBy === 'SYSTEM' && !x.courier
  const mayPick = owner || (!x.courier && x.acceptedBy === member.code)
  const ready = ['accepted', 'scheduled'].includes(order.state)
  const moving = order.state === 'delivering'
  const unpaid = order.state === 'done' && !x.legacy && !x.collectedAt && x.cashDue > 0
  const actions = []
  if (owner && (ready || moving || order.state === 'pending' || order.state === 'review')) actions.push({ key: 'cancel', label: '取消' })
  if ((ready && mayPick) || (owner && moving)) actions.push({ key: 'assign', label: x.courier ? '改派' : '指派' })
  if (owner && order.state === 'review') actions.push({ key: 'approve', label: '核实通过', primary: true })
  if (ready && autoPool && !owner) actions.push({ key: 'claim', label: '我来送', primary: true })
  if (order.state === 'pending') actions.push({ key: 'accept', label: '接单', primary: true })
  if (ready && (owner || mine || mayPick)) actions.push({ key: 'dispatch', label: x.courier ? '开始配送' : '我来配送', primary: true })
  if (moving && (owner || mine)) actions.push({ key: 'complete', label: '确认送达', primary: true })
  if (unpaid && (owner || mine)) actions.push({ key: 'collect', label: '确认收款', primary: true })
  return {
    ...order, actions, canRoute: !!order.address.phone && (ready || moving), pinned: !!(order.address.location || order.deliveryLocation),
    customerPin: !!order.address.location,
    status: unpaid ? '待收款' : states[order.state], time: stamp(order.createdAt).slice(5),
    slot: serverDelivery(order), net: money(order.total), due: money(x.cashDue === undefined ? order.total : x.cashDue),
    hold: money(order.deposit), showReturns: order.lines.some(l => l.returnable),
    payment: order.state === 'cancelled' ? '已取消' : (x.legacy ? '历史订单' : (x.cashDue === 0 ? '无需到付' : (x.collectedAt ? '已收款' : '货到收款'))),
    contact: !!order.address.phone
  }
}
function today() { return stamp(Date.now()).slice(0, 10) }
function fen(value) {
  const match = /^(\d{1,7})(?:\.(\d{1,2}))?$/.exec(String(value).trim())
  return match ? Number(match[1]) * 100 + Number(((match[2] || '') + '00').slice(0, 2)) : -1
}
module.exports = { renderOrder, today, fen }
