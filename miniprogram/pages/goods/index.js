const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const api = require('../../lib/api')
const catalog = require('../../lib/catalog')
const { fen } = require('../../lib/work')
const sheet = require('../../lib/sheet')

Page({
  data: { rows: [], filter: 'all', sheet: '', categories: catalog.categories.slice(1) },
  ...sheet,
  back: ui.back, noop: ui.noop,
  onLoad() { this.setData({ nav: ui.metrics() }) },
  onShow() { this.reload() },
  onPullDownRefresh() { this.reload().finally(() => wx.stopPullDownRefresh()) },
  async reload() {
    try {
      const data = await remote.fetchData('/staff/products')
      const root = /^[a-f0-9]{32}$/.test(data.assetVersion) ? api.origin() + '/assets/' + data.assetVersion : ''
      this.rows = data.products.map(p => ({
        ...p, amount: catalog.money(p.price), image: root ? root + '/products/' + p.id + '.jpg' : catalog.imageFor(p.id)
      }))
      const on = this.rows.filter(p => p.active).length
      this.setData({ ready: true, error: '', live: on, off: this.rows.length - on })
      this.render()
    } catch (e) { this.setData({ ready: false, rows: [], error: e.message }) }
  },
  filter(event) { this.setData({ filter: event.currentTarget.dataset.id }); this.render() },
  render() {
    const filter = this.data.filter
    const rows = this.rows.filter(p => filter === 'all' || (filter === 'on') === p.active)
    this.setData({ rows, emptyGoods: rows.length === 0 })
  },
  fallback(event) {
    const p = this.rows.find(item => item.id === event.currentTarget.dataset.id)
    if (p && /^https:/.test(p.image)) { p.image = catalog.imageFor(p.id); this.render() }
  },
  toggle(event) {
    const p = this.rows.find(item => item.id === event.currentTarget.dataset.id)
    if (!p || this.data.busy) return
    wx.showModal({
      title: p.active ? '下架商品？' : '上架商品？',
      content: p.name + ' · ' + p.spec + (p.active ? ' 下架后不能再下单，历史订单保留。' : ' 将按 ¥' + p.amount + ' 展示。'),
      confirmText: p.active ? '下架' : '上架', confirmColor: p.active ? '#df3a35' : '#087af6',
      success: res => {
        if (res.confirm) this.write('/' + p.id + '/status', 'POST', { active: !p.active })
      }
    })
  },
  edit(event) {
    const id = event.currentTarget.dataset.id
    const original = this.rows.find(item => item.id === id)
    const draft = original ? { ...original } : {
      id: '', name: '', spec: '', unit: '桶', feature: '', description: '', active: false,
      category: '桶装水', position: String(this.rows.length + 1), amount: '', returnable: false
    }
    delete draft.image
    this.showSheet('edit', { draft, editing: !!original, categoryIndex: this.data.categories.indexOf(draft.category) })
  },
  field(event) {
    this.setData({ draft: { ...this.data.draft, [event.currentTarget.dataset.field]: event.detail.value } })
  },
  category(event) {
    const categoryIndex = Number(event.detail.value)
    this.setData({ categoryIndex, draft: { ...this.data.draft, category: this.data.categories[categoryIndex] } })
  },
  save() {
    const data = { ...this.data.draft }
    data.price = fen(data.amount)
    delete data.amount
    if (!/^[a-z0-9][a-z0-9-]{0,31}$/.test(data.id)) return ui.toast('编号支持小写字母、数字和短横线')
    if (!data.name.trim() || !data.spec.trim() || !data.unit.trim()) return ui.toast('请填写品名、规格和单位')
    if (data.price <= 0 || data.price > 100000000) return ui.toast('请核对价格，最多两位小数')
    if (!/^\d{1,5}$/.test(data.position)) return ui.toast('排序请输入 0 至 99999 的整数')
    data.position = Number(data.position)
    if (this.data.editing) this.write('/' + data.id, 'PUT', data)
    else this.write('', 'POST', data)
  },
  async write(path, method, data) {
    if (this.data.busy) return
    this.setData({ busy: true })
    try {
      await remote.fetchData('/staff/products' + path, { method, data })
      this.closeSheet()
      await this.reload()
      ui.toast('商品已更新')
    } catch (e) { ui.toast(e.message) }
    finally { this.setData({ busy: false }) }
  }
})
