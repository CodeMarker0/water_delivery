const ui = require('./ui')
const remote = require('./remote')

function point(value) {
  if (!value || !Number.isFinite(value.latitude) || !Number.isFinite(value.longitude)) return null
  const { latitude, longitude } = value
  if (Math.abs(latitude) > 90 || Math.abs(longitude) > 180 || (Math.abs(latitude) < 1e-6 && Math.abs(longitude) < 1e-6)) return null
  return { latitude: +latitude.toFixed(6), longitude: +longitude.toFixed(6) }
}

// EventChannel keeps destinations out of page URLs and persistent storage.
function pick(options, onChoose) {
  if (!wx.createMapContext) return ui.toast('当前环境不支持地图，请手动填写')
  wx.navigateTo({
    url: '/pages/pin/index',
    events: {
      chosen(data) {
        const pin = data && point(data.point)
        if (pin && onChoose) onChoose({ point: pin, label: data.label || '' })
      }
    },
    success(res) {
      if (res.eventChannel) res.eventChannel.emit('begin', options)
    },
    fail() { ui.toast('地图暂时无法打开') }
  })
}

function copy(address) {
  const text = [address.area, address.room].filter(Boolean).join(' ')
  if (!text) return ui.toast('暂无可复制的地址')
  wx.setClipboardData({ data: text, fail: () => ui.toast('请手动复制地址') })
}
function fallback(address) {
  wx.showModal({
    title: '暂时无法打开地图',
    content: '可以复制收货地址，粘贴到常用地图软件中搜索。',
    confirmText: '复制地址', cancelText: '取消',
    success(result) { if (result.confirm) copy(address) }
  })
}
async function route(id, action, active = () => true) {
  if (!id || !['navigate', 'copy', 'call', 'pin'].includes(action)) return
  // Revalidate assignment before exposing a destination from an old screen.
  const order = await remote.fetchData('/staff/orders/' + encodeURIComponent(id))
  if (!active()) return
  const a = order.address
  if (action === 'call' && order.id === id && a && a.phone) return wx.makePhoneCall({ phoneNumber: a.phone })
  if (order.id !== id || !a || !a.phone || !['accepted', 'scheduled', 'delivering'].includes(order.state)) {
    throw new Error('配送信息已更新，请刷新订单')
  }
  if (action === 'copy') return copy(a)
  const customer = point(a.location)
  if (action === 'pin') {
    if (customer) throw new Error('顾客已标点，请刷新订单')
    return pick({ point: point(order.deliveryLocation), label: a.area, center: remote.mapCenter(),
      job: { id: order.id, version: order.updatedAt } })
  }
  const pin = customer || point(order.deliveryLocation)
  if (!pin || !wx.openLocation) return fallback(a)
  // Never navigate to the approximate district center.
  wx.openLocation({ ...pin, name: '送水目的地', scale: 18,
    fail(err) { if (!/cancel/i.test(err.errMsg || '')) fallback(a) }
  })
}

module.exports = { point, pick, route }
