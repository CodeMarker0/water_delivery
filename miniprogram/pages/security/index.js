const remote = require('../../lib/remote')
const { stamp } = require('../../lib/benefits')
const ui = require('../../lib/ui')

const actions = {
  destination: '配送补点', dispatch_settings: '更新接单与配送设置',
  pair_allowed: '允许网页登录', pair_denied: '拒绝网页请求', action_allowed: '确认网页操作',
  web_login: '网页登录成功', web_logout: '网页退出登录', identity_denied: '微信核验未通过',
  approval_denied: '操作确认未通过', role: '变更身份', suspend: '紧急停用工作台',
  resume: '恢复工作台', revoke: '退出所有设备', approve: '通过订单核实', cancel: '取消订单',
  collect: '确认收款', coupon: '发放优惠券', member: '管理会员', offer: '调整活动', inventory: '切换库存管理', stock: '调整库存'
}
const channels = { mini: '小程序', web: '网页', system: '系统' }
const codePattern = /^[A-Z2-7]{12}$/

Page({
  data: { events: [], code: '', busy: false, ready: false, preview: null, error: '', more: false },
  back: ui.back,
  onLoad() { this.setData({ nav: ui.metrics() }) },
  onShow() {
    this.visible = true
    if (this.data.preview && Date.now() >= this.expires) this.reset()
    if (!this.data.busy) return this.reload()
  },
  onHide() { this.visible = false; this.loading = null },
  onUnload() { this.closed = true; this.onHide(); clearTimeout(this.timeout) },
  onPullDownRefresh() { this.reload().finally(() => wx.stopPullDownRefresh()) },
  async reload(next = false) {
    const req = this.loading = {}
    const offset = next === true ? this.data.events.length : 0
    try {
      const r = await remote.fetchData('/staff/security/events?offset=' + offset + '&limit=20')
      if (!this.visible || this.loading !== req) return
      const entries = r.events.map(e => ({
        id: e.id, action: actions[e.event] || '安全操作', time: stamp(e.createdAt).slice(5),
        actor: (channels[e.channel] || '水站') + (e.actor ? ' · ' + e.actor : ''), target: e.target || ''
      }))
      const events = (offset ? this.data.events : []).concat(entries)
      this.setData({ ready: true, events, empty: !events.length, more: entries.length === 20, error: '' })
    } catch (err) {
      if (this.loading === req) this.setData({ ready: false, events: [], preview: null, code: '', error: err.message })
    } finally { if (this.loading === req) this.loading = null }
  },
  more() { if (this.data.more && !this.loading) return this.reload(true) },
  reset() {
    clearTimeout(this.timeout)
    if (!this.closed) this.setData({ code: '', preview: null, busy: false })
  },
  input(e) {
    if (this.data.preview || this.data.busy) return
    const code = e.detail.value.replace(/[\s-]/g, '').toUpperCase().slice(0, 12)
    this.setData({ code })
    return code
  },
  scan() {
    if (!this.data.ready || this.data.busy || this.data.preview) return
    if (!wx.scanCode) return ui.toast('请手动输入网页配对码')
    wx.scanCode({
      onlyFromCamera: true, scanType: ['qrCode'],
      success: res => {
        if (this.closed) return
        const match = /^QY-WEB-1:([A-Z2-7]{12})$/.exec(res.result || '')
        if (!match) return ui.toast('请扫描清屿后台的确认码')
        this.setData({ code: match[1] })
        this.inspect()
      },
      fail: err => { if (!/cancel/.test(err.errMsg || '')) ui.toast('也可手动输入配对码') }
    })
  },
  async inspect() {
    const { ready, code, busy, preview } = this.data
    if (!ready || busy || preview) return
    if (!codePattern.test(code)) return ui.toast('请输入网页的 12 位配对码')
    this.setData({ busy: true })
    try {
      const p = await remote.fetchData('/staff/web/inspect', { method: 'POST', data: { pair: code } })
      if (this.closed) return
      const duration = Math.min(120, Math.max(1, p.expiresIn)) * 1000
      this.expires = Date.now() + duration
      this.setData({ preview: { summary: p.summary, browser: p.browser, login: p.login, display: code.match(/.{4}/g).join(' ') } })
      this.timeout = setTimeout(() => { if (!this.data.busy) { this.reset(); if (this.visible) ui.toast('请求已过期') } }, duration)
    } catch (err) {
      if (!this.closed) { this.reset(); ui.toast(err.message) }
    } finally { if (!this.closed) this.setData({ busy: false }) }
  },
  async decide(e) {
    const { code, busy, preview } = this.data
    const choice = e.currentTarget.dataset.choice
    if (!preview || busy || !['allow', 'deny'].includes(choice)) return
    if (Date.now() >= this.expires) { this.reset(); return ui.toast('请求已过期') }
    const allow = choice === 'allow'
    this.setData({ busy: true })
    try {
      await remote.fetchData('/staff/web/decide', { method: 'POST', data: { pair: code, allow } })
      if (!this.closed) ui.toast(allow ? '已确认，请返回网页' : '已拒绝')
    } catch (err) { if (!this.closed) ui.toast(err.message) }
    finally {
      this.reset()
      if (this.visible) await this.reload()
    }
  }
})
