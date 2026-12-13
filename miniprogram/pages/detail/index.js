const ui = require('../../lib/ui')
const store = require('../../lib/store')
const { again, watch, stop, stages } = require('../../lib/order-view')
const remote = require('../../lib/remote')

Page({
  data: { order: null, stage: {}, steps: ['已下单', '配送中', '已送达'] },
  back: ui.back,
  again,
  onLoad(query) { this.setData({ nav: ui.metrics(), id: query.id || '', fresh: query.new === '1' }) },
  onShow() { this.visible = true; this.refresh() },
  onHide() { this.visible = false; stop(this) },
  onUnload() { this.visible = false; stop(this) },

  async refresh() {
    stop(this)
    if (remote.enabled()) {
      try {
        await remote.detail(this.data.id)
        this.setData({ error: '' })
      } catch (error) {
        this.setData({ error: error.message })
        if (this.visible && error.status !== 404) this.statusTimer = setTimeout(() => this.refresh(), 10000)
        return
      }
    }
    const order = store.getOrder(this.data.id)
    if (!order) return this.setData({ order: null })
    this.setData({ order, stage: stages[order.status] })
    watch(this, [order], () => this.refresh())
  },
  async finish(next) {
    if (this.changing) return
    if (!this.data.order.online) {
      if (store.finish(this.data.id, next)) this.refresh()
      return
    }
    this.changing = true
    stop(this)
    try {
      await remote.finish(this.data.id, next === 'done' ? 'receive' : 'cancel')
    } catch (error) {
      ui.toast(error.message)
    } finally {
      this.changing = false
      this.refresh()
    }
  },
  cancel() {
    ui.ask('取消这笔订单？', '取消后，水站将停止安排本次配送。', '确认取消', () => {
      this.finish('cancelled')
    })
  },
  receive() {
    wx.showModal({
      title: '确认已收到商品？', content: '请核对商品和退回的空桶数量。', confirmText: '已收到',
      confirmColor: '#087af6', cancelText: '还没收到',
      success: result => {
        if (result.confirm) this.finish('done')
      }
    })
  },
  copy() { wx.setClipboardData({ data: this.data.id }) },
  orders() { ui.tab('orders') },
  home() { ui.tab('home') }
})
