const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const { displayEntry, period } = require('../../lib/management')
const { today } = require('../../lib/work')

const categories = [
  { id: 'all', title: '全部流水' }, { id: 'funds', title: '资金' }, { id: 'orders', title: '订单' },
  { id: 'inventory', title: '库存' }, { id: 'products', title: '商品' }, { id: 'team', title: '成员' }, { id: 'offers', title: '优惠' }
]

Page({
  data: { rows: [], categories, index: 0, ref: '', from: '', to: '', loading: false },
  back: ui.back,
  onLoad(query = {}) {
    const range = query.from && query.to ? { from: query.from, to: query.to } : (query.ref ? {} : period('week'))
    this.setData({ nav: ui.metrics(), today: today(), ...range, ref: query.ref || '',
      index: Math.max(0, categories.findIndex(c => c.id === query.category)) })
  },
  onShow() { return this.load() },
  onPullDownRefresh() { this.load().finally(() => wx.stopPullDownRefresh()) },
  onReachBottom() { if (!this.data.loading && this.data.more) return this.load(true) },
  reset() { this.setData({ ref: '', from: '', to: '', index: 0 }); return this.load() },
  input(e) { this.setData({ ref: e.detail.value, more: false }) },
  category(e) { this.setData({ index: Number(e.detail.value) }); return this.load() },
  range(e) { this.setData({ [e.currentTarget.dataset.key]: e.detail.value }); return this.load() },
  search() { return this.load() },
  async load(more = false) {
    const request = this.request = {}
    const { ref, from, to, index } = this.data
    const offset = more === true ? this.data.rows.length : 0
    this.setData({ loading: true, error: '' })
    try {
      const query = ref.trim()
      const path = '/staff/entries' + (query ? '/search' : '') + '?category=' + categories[index].id +
        '&from=' + from + '&to=' + to + '&offset=' + offset + '&limit=30'
      const data = await remote.fetchData(path, query ? { method: 'POST', data: { query } } : {})
      if (this.request !== request) return
      const rows = (offset ? this.data.rows : []).concat(data.entries.map(displayEntry))
      this.setData({ rows, empty: rows.length === 0, more: data.entries.length === 30 })
    } catch (e) {
      if (this.request === request) this.setData({ error: e.message, rows: [], more: false })
    } finally { if (request === this.request) this.setData({ loading: false }) }
  },
  copy(e) {
    const data = e.currentTarget.dataset.ref
    if (data) wx.setClipboardData({ data })
  }
})
