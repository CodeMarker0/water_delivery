const catalog = require('./catalog')
const api = require('./api')
const hostKey = () => 'qingyu.invite.' + api.origin()
let current

function remember(options = {}) {
  if (!api.origin() || !/^[a-f0-9]{24}$/.test(options.invite || '')) return
  try {
    if (!wx.getStorageSync(hostKey())) wx.setStorageSync(hostKey(), options.invite)
  } catch {}
}

function setMember(token) {
  current = { host: api.origin(), token: token || '' }
}

async function attribute(send) {
  const key = hostKey()
  const token = wx.getStorageSync(key)
  if (!/^[a-f0-9]{24}$/.test(token || '')) return
  await send('/referral', { method: 'POST', data: { token } })
  wx.removeStorageSync(key)
}

function shareFor(id) {
  const p = id && catalog.product(id)
  const params = []
  if (p && /^[a-z0-9][a-z0-9-]{0,31}$/.test(id)) params.push('sku=' + id)
  if (current && current.host === api.origin() && /^[a-f0-9]{24}$/.test(current.token)) params.push('invite=' + current.token)
  const query = params.join('&')
  return {
    title: p ? p.name + ' · ' + p.spec : '清屿送水 · 选好时间，送水到家',
    path: '/pages/home/index' + (query ? '?' + query : ''),
    imageUrl: p ? p.image : '/assets/covers/island.jpg'
  }
}

function timeline() {
  const card = shareFor()
  return { title: card.title, imageUrl: card.imageUrl, query: card.path.split('?')[1] || '' }
}

module.exports = { remember, setMember, attribute, shareFor, timeline }
