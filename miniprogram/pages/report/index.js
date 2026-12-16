const remote = require('../../lib/remote')
const ui = require('../../lib/ui')
const { money } = require('../../lib/catalog')
const { period } = require('../../lib/management')
const { today } = require('../../lib/work')

const values = (title, amount) => ({ title, value: '¥' + money(amount) })
function present(data) {
  const s = data.summary
  const conversion = data.visitors ? Math.round(1000 * data.orderingVisitors / data.visitors) / 10 + '%' : '—'
  const metrics = [
    { title: '访问人数', value: data.visitors ?? '—' }, { title: '下单访客', value: data.orderingVisitors ?? '—' },
    { title: '访客下单率', value: conversion },
    { title: '下单笔数', value: s.orders }, { title: '下单人数', value: data.customers },
    { title: '新增会员', value: data.newMembers }, { title: '已送达', value: data.delivered },
    { title: '取消订单', value: data.cancelled }, { title: '结清件数', value: data.units }
  ]
  const amounts = [
    values('商品结清', s.sales - s.deposits), values('桶押金', s.deposits),
    values('优惠券抵扣', data.discount), values('结清单余额支付', data.walletPaid),
    values('结清单到付', data.collectedOnSales)
  ]
  const funds = [
    values('到付收款', s.collected), values('微信充值', s.topups),
    values('余额消费', s.spent), values('取消退回余额', s.refund)
  ]
  return {
    sales: money(s.sales), count: s.salesCount, average: s.salesCount ? '¥' + money(Math.round(s.sales / s.salesCount)) : '—',
    outstanding: money(s.outstanding), waiting: s.waiting === undefined ? s.pending : s.waiting, pending: s.pending, balance: money(s.balance),
    products: data.products.map((p, i) => ({ ...p, rank: i + 1, gross: money(p.gross) })),
    couriers: data.couriers.map((c, i) => ({ ...c, rank: i + 1, label: c.name || '历史配送' })),
    hasProducts: data.products.length > 0, hasCouriers: data.couriers.length > 0, metrics, amounts, funds
  }
}

Page({
  data: {
    tab: 'week', metric: 'sales', bars: [], selected: 0,
    ranges: [{ id: 'today', label: '今日' }, { id: 'yesterday', label: '昨日' },
      { id: 'week', label: '近7天' }, { id: '30', label: '近30天' }, { id: 'custom', label: '自选' }]
  },
  back: ui.back,
  onLoad() { this.setData({ nav: ui.metrics(), ...period('week'), today: today() }) },
  onShow() {
    if (this.data.today !== today()) {
      this.setData({ today: today(), ...(this.data.tab === 'custom' ? {} : period(this.data.tab)) })
    }
    return this.load()
  },
  onPullDownRefresh() { this.load().finally(() => wx.stopPullDownRefresh()) },
  range(event) {
    const tab = event.currentTarget.dataset.id
    this.setData({ tab, ...(tab === 'custom' ? {} : period(tab)) })
    return this.load()
  },
  date(event) {
    const next = { from: this.data.from, to: this.data.to, [event.currentTarget.dataset.key]: event.detail.value }
    if (next.from > next.to || Date.parse(next.to) - Date.parse(next.from) > 92 * 86400000) return ui.toast('请选择 1 至 93 天')
    this.setData(next)
    return this.load()
  },
  async load() {
    const request = this.request = {}
    const { from, to } = this.data
    this.setData({ loading: true, error: '' })
    try {
      const data = await remote.fetchData('/staff/report?from=' + from + '&to=' + to)
      if (this.request !== request) return
      this.days = data.days
      this.setData({ ...present(data), ...this.graph(this.data.metric, data.days.length - 1), ready: true, fromShown: from, toShown: to })
    } catch (e) {
      if (this.request === request) this.setData({ error: e.message, ready: false })
    } finally { if (this.request === request) this.setData({ loading: false }) }
  },
  graph(metric, selected) {
    const peak = Math.max(1, ...this.days.map(d => d[metric] || 0))
    const bars = this.days.map((day, i) => ({
      date: day.date, active: i === selected, height: day[metric] ? Math.max(3, Math.round(day[metric] / peak * 100)) : 0
    }))
    const day = this.days[selected]
    const label = metric === 'sales' ? '结清 ¥' + money(day.sales)
      : metric === 'visitors' ? (day.visitors ?? '—') + ' 位访客' : day.orders + ' 笔订单'
    return { bars, showChart: bars.length > 1, selected, metric, focus: day.date.slice(5) + '　' + label }
  },
  metric(event) { this.setData(this.graph(event.currentTarget.dataset.id, this.data.selected)) },
  inspect(event) { this.setData(this.graph(this.data.metric, Number(event.currentTarget.dataset.index))) },
  ledger(e) {
    if (this.data.loading) return
    ui.go('ledger', '?from=' + this.data.from + '&to=' + this.data.to + '&category=' + (e.currentTarget.dataset.category || 'all'))
  }
})
