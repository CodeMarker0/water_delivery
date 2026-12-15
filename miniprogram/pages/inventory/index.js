const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const { staffProducts } = require('../../lib/management')
const { stamp } = require('../../lib/benefits')
const catalog = require('../../lib/catalog')
const sheet = require('../../lib/sheet')

function history(rows) {
  const names = { count: '盘点', order: '订单扣减', cancel: '取消返还' }
  return rows.map(r => ({
    ...r, label: names[r.kind], when: stamp(r.createdAt).slice(5),
    change: !r.tracked ? '不限量' : ((r.delta > 0 ? '+' : '') + r.delta)
  }))
}

Page({
  data: {
    sheet: '', rows: [], filter: 'all', movements: [], mode: 'count', quantity: '',
    filters: [{ id: 'all', title: '全部' }, { id: 'low', title: '库存紧张' }, { id: 'empty', title: '售罄' }],
    modes: [{ id: 'count', title: '盘点' }, { id: 'add', title: '补货' }, { id: 'unlimited', title: '不限量' }]
  },
  ...sheet, back: ui.back, noop: ui.noop,
  onLoad() { this.setData({ nav: ui.metrics() }) },
  onShow() { return this.reload() },
  onPullDownRefresh() { this.reload().finally(() => wx.stopPullDownRefresh()) },
  async reload() {
    const request = this.loadRequest = {}
    try {
      const data = await remote.fetchData('/staff/products')
      if (this.loadRequest !== request) return
      this.products = staffProducts(data)
      this.setData({ ready: true, error: '', enabled: data.inventoryEnabled,
        tracked: this.products.filter(p => p.tracked).length,
        low: this.products.filter(p => p.low).length, soldOut: this.products.filter(p => p.soldOut).length })
      this.render()
    } catch (e) {
      if (this.loadRequest === request) this.setData({ ready: false, error: e.message, sheet: '', rows: [] })
    }
  },
  render() {
    const { filter } = this.data
    const rows = this.products.filter(p => filter === 'all' || (filter === 'empty' ? p.soldOut : p.low))
    this.setData({ rows, empty: !rows.length })
  },
  filter(event) { this.setData({ filter: event.currentTarget.dataset.id }); this.render() },
  fallback(event) {
    const p = this.products.find(r => r.id === event.currentTarget.dataset.id)
    if (p && /^https?:/.test(p.image)) { p.image = catalog.fallbackPhoto(p); this.render() }
  },
  toggle(e) {
    const enabled = e.detail.value
    if (this.data.busy || this.data.enabled === enabled) return
    wx.showModal({
      title: enabled ? '开启库存管理？' : '暂停库存管理？',
      content: enabled ? '已录入库存的 ' + this.data.tracked + ' 款商品将按剩余数量销售。库存为 0 的商品显示售罄。'
        : '新订单将不再扣减库存，已记录的数量和变动明细会保留。',
      confirmText: enabled ? '开启' : '暂停', confirmColor: '#087af6',
      success: res => res.confirm ? this.write('', { enabled }) : this.setData({ enabled: !enabled }),
      fail: () => this.setData({ enabled: !enabled })
    })
  },
  edit(e) {
    const item = this.products.find(p => p.id === e.currentTarget.dataset.id)
    if (!item || this.data.busy) return
    this.showSheet('stock', { target: item, mode: 'count', quantity: item.tracked ? String(item.stock) : '',
      movements: [], loaded: false, historyError: '', more: false })
    return this.history()
  },
  async history(event) {
    const { target, movements } = this.data
    const offset = event && event.currentTarget.dataset.more ? movements.length : 0
    const request = this.historyRequest = {}
    try {
      const data = await remote.fetchData('/staff/inventory/' + target.id + '/history?limit=15&offset=' + offset)
      if (this.historyRequest !== request) return
      const rows = (offset ? movements : []).concat(history(data.movements))
      this.setData({ movements: rows, loaded: true, noHistory: !rows.length, historyError: '', more: data.movements.length === 15 })
    } catch (e) {
      if (this.historyRequest === request) this.setData({ historyError: e.message })
    }
  },
  mode(e) {
    const mode = e.currentTarget.dataset.id
    const item = this.data.target
    this.setData({ mode, quantity: mode === 'count' && item.tracked ? String(item.stock) : '' })
  },
  input(e) { this.setData({ quantity: e.detail.value }) },
  save() {
    const { mode, target, quantity } = this.data
    const data = { version: target.stockVersion, tracked: mode !== 'unlimited' }
    if (data.tracked) {
      if (!/^\d{1,8}$/.test(quantity) || (mode === 'add' && Number(quantity) < 1)) return ui.toast('请输入有效的整数数量')
      data.quantity = Number(quantity) + (mode === 'add' ? target.stock : 0)
      if (data.quantity > 99999999) return ui.toast('库存不能超过 99999999')
    }
    return this.write('/' + target.id, data)
  },
  async write(path, data) {
    if (this.data.busy) return
    this.setData({ busy: true })
    try {
      await remote.fetchData('/staff/inventory' + path, { method: 'PUT', data })
      this.closeSheet()
      await this.reload()
      ui.toast('库存设置已更新')
    } catch (e) {
      if (!path || e.status === 409 || e.status === 403) { this.closeSheet(); await this.reload() }
      ui.toast(e.message)
    } finally { this.setData({ busy: false }) }
  }
})
