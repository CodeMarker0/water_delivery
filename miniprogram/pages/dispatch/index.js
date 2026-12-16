const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const destination = require('../../lib/destination')
Page({
  data: { nav: {}, ready: false, busy: false, error: '', autoAccept: true, center: null, canPin: false },
  back: ui.back,
  onLoad() { this.setData({ nav: ui.metrics(), canPin: !!wx.createMapContext }) },
  onShow() {
    if (this.pendingCenter) {
      const center = this.pendingCenter
      this.pendingCenter = null
      return this.confirm('设置默认地图中心？', '这个位置会公开给顾客，作为打开地图的起点。请确认选中了公共地标。', { center })
    }
    if (!this.data.busy && !this.confirming) return this.reload()
  },
  onUnload() { this.closed = true; this.pending = null },
  onPullDownRefresh() { this.reload().finally(() => wx.stopPullDownRefresh()) },
  apply(d) {
    remote.setCenter(d.center)
    this.setData({ autoAccept: d.autoAccept, center: d.center || null, version: d.version,
      notificationsEnabled: !!d.notificationsEnabled, error: '', ready: true })
  },
  async reload() {
    if (this.data.busy || this.confirming) return
    const pending = this.pending = {}
    try {
      const result = await remote.fetchData('/staff/dispatch-settings')
      if (this.pending === pending) this.apply(result)
    } catch (err) {
      if (this.pending === pending) this.setData({ ready: false, error: err.message, center: null })
    }
  },
  confirm(title, content, updates) {
    if (this.data.busy || this.confirming || !this.data.ready || this.closed) return
    this.confirming = true
    this.pending = null
    wx.showModal({ title, content, confirmText: '确认修改', confirmColor: '#087af6',
      success: result => { if (result.confirm) this.save(updates) },
      complete: () => { this.confirming = false; if (!this.closed) this.setData({ autoAccept: this.data.autoAccept }) }
    })
  },
  toggle(e) {
    const enabled = !!e.detail.value
    this.setData({ autoAccept: this.data.autoAccept })
    this.confirm(enabled ? '开启自动接单？' : '关闭自动接单？',
      (enabled ? '普通订单和已核实订单将自动接单，仍需安排配送。' : '新订单需要老板或送水工手动接单。') + '当前订单不受影响。',
      { autoAccept: enabled })
  },
  select() {
    if (this.data.busy || this.confirming || !this.data.ready) return
    destination.pick({ point: this.data.center, station: true }, ({ point }) => {
      if (!this.closed) this.pendingCenter = point
    })
  },
  clear() { this.confirm('移除默认中心？', '可按收货地址估算区域或手动搜索，不影响已有标点。', { clearCenter: true }) },
  view() {
    const point = destination.point(this.data.center)
    if (point && wx.openLocation) wx.openLocation({ ...point, name: '默认地图中心', scale: 14 })
  },
  async save(values) {
    if (this.closed || this.data.busy) return
    this.setData({ busy: true })
    this.pending = null
    try {
      const d = await remote.fetchData('/staff/dispatch-settings', { method: 'PUT', data: { ...values, version: this.data.version } })
      if (!this.closed) { this.apply(d); ui.toast('设置已保存') }
    } catch (err) {
      if (this.closed) return
      this.setData({ busy: false })
      this.confirming = false
      await this.reload()
      ui.toast(err.message)
    } finally { if (!this.closed) this.setData({ busy: false }) }
  }
})
