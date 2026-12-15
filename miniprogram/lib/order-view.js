const store = require('./store')
const ui = require('./ui')
const { acceptDelay } = require('./rules')

function again(event) {
  const id = event.currentTarget.dataset.id
  if (store.getOrder(id)) ui.go('checkout', '?again=' + id)
}

// Schedule only the next visible change, then stop when the page is hidden.
function watch(page, orders, refresh) {
  stop(page)
  if (orders.some(order => order.online)) {
    if (page.visible && orders.some(order => order.active)) page.statusTimer = setTimeout(refresh, 8000)
    return
  }
  const times = orders.map(order => {
    if (order.status === 'pending') return order.createdAt + acceptDelay
    if (order.status === 'scheduled') return Number(order.slot.id)
    return Infinity
  })
  const next = Math.min(...times)
  if (Number.isFinite(next)) page.statusTimer = setTimeout(refresh, Math.max(30, next - Date.now() + 30))
}

function stop(page) { clearTimeout(page.statusTimer) }

const stages = {
  review: { heading: '等待水站核实', caption: '订单已提交，请保持电话畅通', step: 1 },
  pending: { heading: '下单成功', caption: '等待水站接单', step: 1 },
  accepted: { heading: '已接单', caption: '水站正在备水', step: 1 },
  scheduled: { heading: '已预约', caption: '水站已接单', step: 1 },
  delivering: { heading: '配送中', caption: '送水员正在路上', step: 2 },
  done: { heading: '已送达', caption: '订单已完成', step: 3 },
  cancelled: { heading: '已取消', caption: '本单无需付款', step: 0 }
}

module.exports = { again, watch, stop, stages }
