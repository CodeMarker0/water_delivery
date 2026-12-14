const ui = require('../../lib/ui')
const store = require('../../lib/store')
const { again, watch, stop } = require('../../lib/order-view')
const remote = require('../../lib/remote')

Page({
  data: {
    filter: 'all', list: [], emptyList: true,
    options: [
      { key: 'all', name: '全部' }, { key: 'active', name: '进行中' },
      { key: 'done', name: '已完成' }, { key: 'cancelled', name: '已取消' }
    ],
    placeholders: {
      all: '还没有订单', active: '暂无进行中的订单',
      done: '暂无已完成的订单', cancelled: '暂无已取消的订单'
    }
  },
  onLoad() { this.setData({ nav: ui.metrics() }) },
  onShow() {
    this.visible = true
    this.refresh()
  },
  onHide() { this.visible = false; stop(this) },
  onUnload() { this.visible = false; stop(this) },
  async refresh(more = false) {
    stop(this)
    if (remote.enabled()) {
      if (this.fetching) return
      this.fetching = true
      this.setData({ fetching: true })
      try {
        const catalogOnly = !(await remote.canOrder())
        this.setData({ catalogOnly })
        if (catalogOnly) return this.setData({ list: [], hasMore: false, error: '' })
        await remote.orders(more ? store.read().orders.length : 0)
        this.setData({ error: '' })
      } catch (error) {
        this.setData({ error: error.message })
        return
      } finally {
        this.fetching = false
        this.setData({ fetching: false })
      }
    }
    const latest = store.read().orders[0]
    if (latest && this.lastOrder !== latest.id) {
      this.setData({ filter: 'all' })
      this.lastOrder = latest.id
    }
    this.renderList()
  },
  retry() { this.refresh() },
  more() { this.refresh(true) },
  renderList() {
    const now = Date.now()
    const orders = store.read().orders.map(o => store.present(o, now))
    const { filter } = this.data
    const list = orders.filter(order =>
      filter === 'all' || order.status === filter || (filter === 'active' && order.active)
    )
    this.setData({ list, emptyList: list.length === 0, hasMore: !!store.read().hasMore })
    if (this.visible && orders.length <= 50) watch(this, orders, () => this.refresh())
  },
  choose(event) {
    this.setData({ filter: event.currentTarget.dataset.key })
    this.renderList()
  },
  viewOrder(event) { ui.go('detail', '?id=' + event.currentTarget.dataset.id) },
  shop() { ui.tab('home') },
  again
})
