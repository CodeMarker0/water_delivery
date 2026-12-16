// Public configuration only. Never embed the merchant token or WeChat AppSecret here.
const productionOrigin = 'https://water.byterunning.cn'
const localOrigin = 'http://127.0.0.1:8090'
const localFlag = 'qingyu.use-local-api.v1'
const sessions = {}
const employeeHosts = {}
let selected

function canSwitch() {
  if (typeof wx === 'undefined' || !wx.request || !wx.getDeviceInfo) return false
  return wx.getDeviceInfo().platform === 'devtools'
}

function mode() {
  if (typeof wx === 'undefined' || !wx.request) return 'demo'
  if (!canSwitch()) return 'production'
  if (selected) return selected
  const saved = wx.getStorageSync(localFlag)
  if (saved === true) return 'local'
  if (['local', 'demo', 'production'].includes(saved)) return saved
  const info = wx.getAccountInfoSync && wx.getAccountInfoSync().miniProgram
  return info && /^wx[a-f0-9]{16}$/.test(info.appId) ? 'production' : 'demo'
}

function origin() {
  const current = mode()
  return current === 'production' ? productionOrigin : (current === 'local' ? localOrigin : '')
}

function send(host, path, method, data, headers, binary = false) {
  return new Promise((resolve, reject) => {
    wx.request({
      url: host + '/api/v1' + path, method, data,
      header: { 'content-type': binary ? 'application/octet-stream' : 'application/json', 'X-Wallet-View': 'total', ...headers },
      timeout: binary ? 30000 : 10000,
      success(res) {
        if (res.statusCode >= 200 && res.statusCode < 300) return resolve(res.data)
        const payload = res.data || {}
        const error = new Error(payload.message || (res.statusCode === 413 ? '图片太大，请压缩后再试' : '服务暂时不可用'))
        error.status = res.statusCode
        error.code = payload.code
        reject(error)
      },
      fail() { reject(new Error(host === localOrigin ? '无法连接本机送水服务' : '网络不可用，请重试')) }
    })
  })
}

function wechatCode() {
  return new Promise((resolve, reject) => wx.login({
    timeout: 10000,
    success(result) {
      if (result.code) resolve({ code: result.code })
      else reject(new Error('微信登录失败'))
    },
    fail() { reject(new Error('微信登录失败')) }
  }))
}

async function authenticate(host) {
  const local = host === localOrigin
  const deviceKey = 'qingyu.device.v1'
  const credentials = local ? { deviceKey: wx.getStorageSync(deviceKey) || '' } : await wechatCode()
  const response = await send(host, '/session', 'POST', credentials, {})
  if (!response || !response.token) throw new Error('登录服务暂不可用')
  if (local && response.deviceKey) wx.setStorageSync(deviceKey, response.deviceKey)
  employeeHosts[host] = response.staff === true
  return response.token
}

function sessionFor(host) {
  if (!sessions[host]) {
    const session = authenticate(host).catch(error => {
      if (sessions[host] === session) delete sessions[host]
      throw error
    })
    sessions[host] = session
  }
  return sessions[host]
}

// Warm the same login used by private requests. Keep the token inside this module.
async function signIn() {
  const host = origin()
  if (host) await sessionFor(host)
}

// Share one login among concurrent requests, and try an expired session only once.
async function request(path, options = {}) {
  const { method = 'GET', data, key, host = origin(), publicAccess = false, binary = false } = options
  if (!host) throw new Error('未启用送水服务')
  const headers = key ? { 'Idempotency-Key': key } : {}
  if (publicAccess) return send(host, path, method, data, headers, binary)
  for (let retry = 0; retry < 2; retry++) {
    const session = sessionFor(host)
    try {
      const token = await session
      const sensitive = method !== 'GET' && /^\/staff\/(?:members\/[A-Z2-7]{12}|orders\/[^/]+\/(?:cancel|collect|approve)|coupons|offers|dispatch-settings|web\/decide)$/.test(path)
      const subscribing = method === 'POST' && path === '/staff/subscribe' && data && data.enabled === true
      if ((sensitive || subscribing) && host === productionOrigin) headers['X-WeChat-Confirm'] = (await wechatCode()).code
      return await send(host, path, method, data, { ...headers, Authorization: 'Bearer ' + token }, binary)
    } catch (error) {
      // Session acquisition clears its own rejected promise. A transient
      // network or feature failure does not expire an otherwise valid token.
      if (error.status === 401 && sessions[host] === session) delete sessions[host]
      if (error.status !== 401 || retry) throw error
    }
  }
}

async function switchMode(next) {
  if (!canSwitch()) throw new Error('仅支持微信开发者工具')
  if (!['local', 'demo', 'production'].includes(next)) throw new Error('未知数据源')
  if (next === 'local') await request('/addresses', { host: localOrigin })
  if (next === 'production') await request('/catalog', { host: productionOrigin, publicAccess: true })
  wx.setStorageSync(localFlag, next)
  selected = next
}

const switchLocal = enable => switchMode(enable ? 'local' : 'demo')
const signedIn = () => !!sessions[origin()]
const staff = () => signedIn() && !!employeeHosts[origin()]
module.exports = { origin, staff, request, canSwitch, switchMode, mode, switchLocal, signedIn, signIn }
