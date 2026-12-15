const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const { money } = require('../../lib/catalog')
const { today, renderOrder } = require('../../lib/work')
const sheet = require('../../lib/sheet')
const { stamp } = require('../../lib/benefits')

Page({
  data: {
    ready: false, rows: [], team: [], filter: 'active', sheet: '', updating: false,
    filters: [{ id: 'active', label: '进行中' }, { id: 'pending', label: '待接单' },
      { id: 'unpaid', label: '待收款' }, { id: 'all', label: '全部' }]
  },
  ...sheet,
  back: ui.back, noop: ui.noop,
  onLoad() { this.setData({ nav: ui.metrics() }) },
  onShow() { this.visible = true; this.reload() },
  onHide() { this.visible = false; clearTimeout(this.timer) },
  onUnload() { this.onHide() },
  onPullDownRefresh() { this.reload().finally(() => wx.stopPullDownRefresh()) },
  home() { ui.tab('home') },
  manage(event) {
    const page = event.currentTarget.dataset.page
    if (this.data.owner && ['goods', 'inventory', 'members', 'ledger', 'report', 'security'].includes(page)) ui.go(page)
  },
  async reload(more = false) {
    if (this.loading || this.data.updating) return
    clearTimeout(this.timer)
    this.loading = true
    try {
      const info = await remote.me()
      const member = info.member
      const owner = member.role === 'owner'
      if (!owner && member.role !== 'courier') {
        return this.setData({ forbidden: true, ready: false, rows: [], team: [], owner: false, sheet: '' })
      }
      const { filter } = this.data
      const offset = more === true ? this.data.rows.length : 0
      const prefix = '/staff/orders?state=' + filter + '&limit=25&offset=' + offset
      const [page, team, totals] = await Promise.all([
        remote.fetchData(prefix), remote.fetchData('/staff/team'),
        owner ? remote.fetchData('/staff/summary?from=' + today() + '&to=' + today()) : Promise.resolve(null)
      ])
      if (!this.visible) return
      const fresh = page.orders.map(order => renderOrder(order, member))
      if (!offset) {
        const keys = fresh.filter(o => o.state === 'pending' || o.state === 'review' || o.extra.courier === member.code)
          .map(o => o.id + '-' + (o.extra.courier || 'pending'))
        if (this.previous && filter === this.previous.filter && keys.some(k => !this.previous.keys.includes(k))) {
          if (wx.vibrateShort) wx.vibrateShort({ type: 'light' })
          ui.toast('有新的配送任务')
        }
        this.previous = { filter, keys }
      }
      const rows = offset ? this.data.rows.concat(fresh.filter(r => !this.data.rows.some(old => r.id === old.id))) : fresh
      this.setData({
        ready: true, forbidden: false, error: '', member, owner, team: team.team, rows, emptyOrders: rows.length === 0, more: fresh.length === 25,
        summary: totals && { reviewing: totals.reviewing || 0, orders: totals.orders, sales: money(totals.sales), settled: totals.salesCount, pending: totals.pending,
          collected: money(totals.collected), outstanding: money(totals.outstanding) },
        templateId: info.templateId, refreshed: stamp(Date.now()).slice(11)
      })
    } catch (e) {
      if (e.status === 403) this.setData({ forbidden: true, rows: [], team: [], ready: false, sheet: '', owner: false })
      else this.setData({ error: e.message })
    } finally {
      this.loading = false
      if (this.visible && !this.data.forbidden && this.data.rows.length <= 25) {
        this.timer = setTimeout(() => this.reload(), 10000)
      }
    }
  },
  filter(event) {
    if (this.loading || this.data.updating) return
    this.setData({ filter: event.currentTarget.dataset.id, rows: [], more: false, emptyOrders: false })
    this.reload()
  },
  more() { this.reload(true) },
  phone(event) {
    const order = this.data.rows.find(o => o.id === event.currentTarget.dataset.id)
    if (order && order.address.phone) wx.makePhoneCall({ phoneNumber: order.address.phone })
  },
  act(event) {
    if (this.data.updating) return
    const { id, action } = event.currentTarget.dataset
    const order = this.data.rows.find(o => o.id === id)
    if (!order || !order.actions.some(a => a.key === action)) return
    if (action === 'assign') return this.showSheet('team', { target: order })
    const confirmations = {
      approve: ['订单已核实？', '已与顾客核对地址和数量。通过后订单将进入待接单列表。'],
      cancel: ['取消订单？', '订单将停止配送，已抵扣的余额会退回。'],
      complete: ['确认订单已送达？', order.extra.cashDue ? '送达后还需确认收款 ¥' + order.due + '。' : '本单无需另外收款。'],
      collect: ['确认已收到 ¥' + order.due + '？', '仅在核实实际收款后确认，将记录收款流水。'],
      dispatch: ['开始配送？', (order.extra.courierName || this.data.member.name) + ' · ' + order.slot]
    }
    if (!confirmations[action]) return this.update(id, action)
    const [title, content] = confirmations[action]
    wx.showModal({ title, content, confirmColor: action === 'cancel' ? '#df3a35' : '#087af6',
      success: res => { if (res.confirm) this.update(id, action) } })
  },
  assign(event) {
    const { code } = event.currentTarget.dataset
    if (code === this.data.target.extra.courier) return
    this.update(this.data.target.id, 'assign', { code })
  },
  async update(id, action, data) {
    if (this.data.updating) return
    this.setData({ updating: true })
    try {
      await remote.fetchData('/staff/orders/' + encodeURIComponent(id) + '/' + action, { method: 'POST', data })
      ui.toast(action === 'assign' ? '已指派配送' : '已更新订单')
    } catch (e) { ui.toast(e.message) }
    finally {
      this.closeSheet()
      this.setData({ updating: false })
      await this.reload()
    }
  },
  subscribe() {
    const templateId = this.data.templateId
    if (!templateId) return ui.toast('水站尚未配置微信订阅模板')
    if (!wx.requestSubscribeMessage) return ui.toast('请升级微信版本')
    wx.requestSubscribeMessage({
      tmplIds: [templateId],
      success: async result => {
        if (result[templateId] !== 'accept') return ui.toast('未开启提醒')
        try {
          await remote.fetchData('/staff/subscribe', { method: 'POST', data: { templateId, enabled: true } })
          ui.toast('已订阅一次接单提醒')
          this.reload()
        } catch (e) { ui.toast(e.message) }
      },
      fail: () => ui.toast('未能订阅，请检查微信设置')
    })
  },
  unsubscribe() {
    const templateId = this.data.templateId
    ui.ask('暂停微信提醒？', '工作台仍会显示配送订单。', '暂停', async () => {
      try {
        await remote.fetchData('/staff/subscribe', { method: 'POST', data: { templateId, enabled: false } })
        this.reload()
      } catch (e) { ui.toast(e.message) }
    })
  }
})
