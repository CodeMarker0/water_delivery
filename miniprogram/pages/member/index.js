const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const { displayMember, status, roles } = require('../../lib/management')
const { stamp, vouchers } = require('../../lib/benefits')
const { money } = require('../../lib/catalog')
const { fen } = require('../../lib/work')
const sheet = require('../../lib/sheet')

Page({
  data: { sheet: '', busy: false, orders: [], coupons: [], roles: Object.keys(roles).reverse().map(id => ({ id, name: roles[id] })) },
  ...sheet, back: ui.back, noop: ui.noop,
  onLoad(query) {
    this.code = query.code
    this.setData({ nav: ui.metrics() })
  },
  onShow() { if (!this.data.sheet) return this.reload() },
  onPullDownRefresh() { this.reload().finally(() => wx.stopPullDownRefresh()) },
  async reload() {
    const request = this.request = {}
    try {
      const [data, account] = await Promise.all([remote.fetchData('/staff/members/' + encodeURIComponent(this.code)), remote.me()])
      if (this.request !== request) return
      const m = data.member
      if (m.code !== this.code || account.member.role !== 'owner') throw new Error('请核对会员身份')
      const orders = data.orders.map(o => ({ id: o.id, time: stamp(o.createdAt), amount: money(o.total), status: status[o.state] }))
      this.setData({ ready: true, error: '', member: displayMember(m), self: account.member.code === m.code,
        orders, hasOrders: !!orders.length, coupons: vouchers(data.coupons), hasCoupons: !!data.coupons.length })
    } catch (e) {
      if (this.request === request) this.setData({ ready: false, member: null, sheet: '', orders: [], coupons: [], error: e.message })
    }
  },
  copyCode() { wx.setClipboardData({ data: this.code }) },
  copyOrder(e) { wx.setClipboardData({ data: e.currentTarget.dataset.id }) },
  ledger() { ui.go('ledger', '?ref=' + this.code) },
  open(e) {
    if (this.data.busy) return
    const { member, self } = this.data
    const action = e.currentTarget.dataset.action
    if (action === 'role' && self) return
    const titles = { role: '调整身份', remark: '水站备注', coupon: '发放优惠券' }
    const fields = { role: member.role, name: member.name || member.contactName, confirmCode: '', remark: member.remark,
      title: '水站礼券', amount: '', minimum: '0', days: '30' }
    this.showSheet(action, { sheetTitle: titles[action], fields, sensitive: member.role === 'owner' })
  },
  role(e) {
    const role = e.currentTarget.dataset.id
    this.setData({ fields: { ...this.data.fields, role, confirmCode: '' }, sensitive: role === 'owner' || this.data.member.role === 'owner' })
  },
  input(e) { this.setData({ fields: { ...this.data.fields, [e.currentTarget.dataset.field]: e.detail.value } }) },
  control(e) {
    const { member, self, busy } = this.data
    const action = e.currentTarget.dataset.action
    if (busy || member.role === 'customer' || (self && action !== 'revoke')) return
    const options = {
      suspend: ['紧急停用工作台？', '立即撤销工作台权限和已有登录。请另行改派在途订单，顾客功能保留。', '立即停用'],
      resume: ['恢复工作台权限？', '该会员再次登录后可使用原有的员工权限。', '恢复权限'],
      revoke: ['退出所有设备？', '网页会话将退出，小程序会重新核对微信身份。若需持续停权，请选择紧急停用。', '退出设备']
    }
    if (!options[action]) return
    const [title, text, confirmText] = options[action]
    wx.showModal({ title, content: member.label + ' · ' + this.code + '\n' + text, confirmText,
      confirmColor: action === 'resume' ? '#087af6' : '#d53224',
      success: result => {
        if (result.confirm) this.update({ action, expectedRole: member.role, confirmCode: this.code })
      } })
  },
  restrict() {
    const { member, self, busy } = this.data
    if (self || busy || member.role !== 'customer') return
    const blocked = !member.blocked
    wx.showModal({ title: blocked ? '限制该会员下单？' : '恢复下单？',
      content: member.label + '（尾号 ' + this.code.slice(-4) + '）' + (blocked ? ' 将不能提交新订单。已有订单和余额保留。' : ' 将能正常订水。'),
      confirmText: blocked ? '限制下单' : '恢复下单', confirmColor: blocked ? '#d53224' : '#087af6',
      success: res => { if (res.confirm) this.update({ action: 'preferences', blocked, expectedRole: member.role }) } })
  },
  save() {
    const { fields: f, sheet: action, busy, member, sensitive } = this.data
    if (busy) return
    if (action === 'remark') return this.update({ action: 'preferences', remark: f.remark.trim(), expectedRole: member.role })
    let title, content, data
    if (action === 'role') {
      if (this.data.self) return
      if (member.blocked && f.role !== 'customer') return ui.toast('请先恢复下单权限')
      if (f.role !== 'customer' && !f.name.trim()) return ui.toast('请输入工作台称呼')
      const confirmCode = f.confirmCode.trim().toUpperCase()
      if (sensitive && confirmCode !== this.code) return ui.toast('请核对完整会员编号')
      data = { action: 'role', expectedRole: member.role, role: f.role, name: f.role === 'customer' ? '' : f.name.trim(), confirmCode }
      title = '将身份设为' + roles[f.role] + '？'
      content = member.label + ' · ' + this.code + (f.role === 'owner' ? ' 将获得全部会员、经营数据、库存和员工管理权限。' :
        (f.role === 'courier' ? ' 将能接单和配送。' : ' 将失去工作台权限。'))
    } else if (action === 'coupon') {
      const amount = fen(f.amount), minimum = fen(f.minimum || '0')
      if (!f.title.trim() || amount <= 0 || amount > 1000000 || minimum < 0 || minimum > 1000000) return ui.toast('请核对券名和金额')
      if (!/^\d{1,3}$/.test(f.days) || +f.days < 1 || +f.days > 365) return ui.toast('有效期为 1 至 365 天')
      data = { code: this.code, amount, minimum, title: f.title.trim(), days: Number(f.days) }
      title = '确认发券？'
      content = '向 ' + member.label + '（' + this.code.slice(-4) + '）发放 ¥' + money(amount) + ' 优惠券，' +
        (minimum ? '满 ¥' + money(minimum) + ' 可用' : '无门槛') + '，有效期 ' + data.days + ' 天。'
    } else return
    wx.showModal({ title, content, confirmText: '确认', confirmColor: '#087af6',
      success: res => { if (res.confirm) this.update(data, action === 'coupon') } })
  },
  async update(data, coupon = false) {
    if (this.data.busy) return
    this.setData({ busy: true })
    try {
      if (coupon) {
        const signature = JSON.stringify(data)
        if (!this.attempt || this.attempt.signature !== signature) this.attempt = { key: remote.attemptKey(), signature }
        await remote.fetchData('/staff/coupons', { method: 'POST', data, key: this.attempt.key })
        this.attempt = null
      } else await remote.fetchData('/staff/members/' + this.code, { method: 'PUT', data })
      this.closeSheet()
      await this.reload()
      ui.toast(coupon ? '优惠券已发放' : '会员信息已更新')
    } catch (e) {
      if (e.status === 403 || e.status === 409) { this.closeSheet(); await this.reload() }
      ui.toast(e.message)
    } finally { this.setData({ busy: false }) }
  }
})
