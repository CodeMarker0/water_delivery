const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const { displayMember } = require('../../lib/management')

Page({
  data: {
    rows: [], q: '', filter: 'all',
    filters: [{ id: 'all', text: '全部' }, { id: 'customer', text: '顾客' }, { id: 'staff', text: '水站成员' }, { id: 'blocked', text: '限制下单' }]
  },
  back: ui.back,
  onLoad() { this.setData({ nav: ui.metrics() }) },
  onShow() { return this.reload() },
  onHide() { clearTimeout(this.timer); this.request = null },
  onUnload() { this.onHide() },
  onPullDownRefresh() { this.reload().finally(() => wx.stopPullDownRefresh()) },
  onReachBottom() { if (!this.data.loading && this.data.more) return this.reload(true) },
  input(e) {
    clearTimeout(this.timer)
    this.request = null
    this.setData({ q: e.detail.value, more: false })
    this.timer = setTimeout(() => this.reload(), 300)
  },
  reset() { this.setData({ q: '' }); return this.reload() },
  search() { return this.reload() },
  filter(e) { this.setData({ filter: e.currentTarget.dataset.id }); return this.reload() },
  async reload(more = false) {
    clearTimeout(this.timer)
    const request = this.request = {}
    const { filter, q } = this.data
    const offset = more === true ? this.data.rows.length : 0
    this.setData({ loading: true, error: '' })
    try {
      const query = q.trim()
      const path = '/staff/members' + (query ? '/search' : '') + '?role=' + filter + '&limit=25&offset=' + offset
      const data = await remote.fetchData(path, query ? { method: 'POST', data: { query } } : {})
      if (request !== this.request) return
      const rows = (offset ? this.data.rows : []).concat(data.members.map(displayMember))
      this.setData({ rows, total: data.total, ready: true, empty: rows.length === 0, more: rows.length < data.total && data.members.length > 0 })
    } catch (error) {
      if (request === this.request) this.setData({ rows: [], more: false, error: error.message, ready: false })
    } finally { if (request === this.request) this.setData({ loading: false }) }
  },
  detail(e) { ui.go('member', '?code=' + encodeURIComponent(e.currentTarget.dataset.code)) }
})
