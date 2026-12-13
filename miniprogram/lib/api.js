// Public configuration only. Never embed the merchant token or WeChat AppSecret here.
// For a registered app set an HTTPS origin (no /api/v1 suffix).
const productionOrigin = ''
const localOrigin = 'http://127.0.0.1:8090'
const localFlag = 'qingyu.use-local-api.v1'
const sessions = {}
let useLocal

function canSwitch() {
  if (typeof wx === 'undefined' || productionOrigin || !wx.request || !wx.getDeviceInfo) return false
  return wx.getDeviceInfo().platform === 'devtools'
}

function origin() {
  if (productionOrigin) return productionOrigin
  if (useLocal === undefined && canSwitch()) useLocal = !!wx.getStorageSync(localFlag)
  return useLocal ? localOrigin : ''
}

function send(host, path, method, data, headers) {
  return new Promise((resolve, reject) => {
    wx.request({
      url: host + '/api/v1' + path, method, data,
      header: { 'content-type': 'application/json', ...headers }, timeout: 10000,
      success(res) {
        if (res.statusCode >= 200 && res.statusCode < 300) return resolve(res.data)
        const payload = res.data || {}
        const error = new Error(payload.message || '服务暂时不可用')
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
  if (local && response.deviceKey) wx.setStorageSync(deviceKey, response.deviceKey)
  return response.token
}

// Share one login among concurrent requests, and try an expired session only once.
async function request(path, options = {}) {
  const { method = 'GET', data, key, host = origin(), publicAccess = false } = options
  if (!host) throw new Error('未启用送水服务')
  const headers = key ? { 'Idempotency-Key': key } : {}
  if (publicAccess) return send(host, path, method, data, headers)
  for (let retry = 0; retry < 2; retry++) {
    if (!sessions[host]) sessions[host] = authenticate(host)
    const session = sessions[host]
    try {
      const token = await session
      return await send(host, path, method, data, { ...headers, Authorization: 'Bearer ' + token })
    } catch (error) {
      if ((error.status === 401 || !error.status || error.status >= 500) && sessions[host] === session) delete sessions[host]
      if (error.status !== 401 || retry) throw error
    }
  }
}

async function switchLocal(enable) {
  if (!canSwitch()) throw new Error('仅支持微信开发者工具')
  if (enable) await request('/addresses', { host: localOrigin })
  wx.setStorageSync(localFlag, enable)
  useLocal = enable
}

module.exports = { origin, request, canSwitch, switchLocal }
