const remote = require('../../lib/remote')
const store = require('../../lib/store')
const ui = require('../../lib/ui')
const api = require('../../lib/api')
const { money } = require('../../lib/catalog')
const { stamp, vouchers } = require('../../lib/benefits')

const labels = { recharge: '微信充值', spend: '订单抵扣', refund: '取消订单退回' }
function present(e) {
  const delta = e.amount
  return { id: e.id, label: labels[e.kind] || '余额变动', positive: delta > 0, time: stamp(e.createdAt),
    amount: (delta > 0 ? '+' : '−') + money(Math.abs(delta)), balance: money(e.balance) }
}

function pay(params) {
  return new Promise((resolve, reject) => wx.requestPayment({
    timeStamp: params.timeStamp, nonceStr: params.nonceStr, package: params.package,
    signType: params.signType, paySign: params.paySign,
    success: resolve,
    fail(err) { reject(new Error(/cancel/.test(err.errMsg || '') ? '已取消支付' : '请核对微信支付记录')) }
  }))
}

Page({
  data: { tab: 'balance', coupons: [], entries: [], balance: '—', couponCount: null, busy: false },
  back: ui.back,
  onLoad(options) {
    const snapshot = store.read().summary
    this.setData({
      nav: ui.metrics(), tab: options.tab === 'coupons' ? 'coupons' : 'balance',
      balance: snapshot ? snapshot.balance : '—', couponCount: snapshot ? snapshot.couponCount : null
    })
  },
  onShow() { return this.refresh() },
  choose(event) { this.setData({ tab: event.currentTarget.dataset.tab }) },
  home() { ui.tab('home') },
  async refresh() {
    if (this.refreshing) return
    this.refreshing = true
    try {
      const [account, ledger] = await Promise.all([remote.me(), remote.fetchData('/wallet/entries?limit=30')])
      const { member, offer } = account
      this.key = 'qingyu.topup.' + api.origin() + '.' + member.code
      this.offer = offer
      const pending = wx.getStorageSync(this.key)
      this.setData({
        ready: true, error: '', coupons: vouchers(account.coupons), couponCount: account.coupons.length,
        hasEntries: ledger.entries.length > 0,
        balance: money(member.balance),
        enabled: account.paymentEnabled && offer.recharge > 0,
        recharge: money(offer.recharge), credit: money(offer.credit), pending: !!(pending && pending.id),
        entries: ledger.entries.map(present), more: ledger.entries.length === 30
      })
    } catch (error) {
      this.setData({ error: error.message, enabled: false })
      if (error.status === 401) this.setData({ balance: '—', couponCount: null, ready: false, pending: false, entries: [], coupons: [] })
    }
    finally { this.refreshing = false }
  },
  async loadMore() {
    if (this.loading) return
    this.loading = true
    try {
      const rows = await remote.fetchData('/wallet/entries?limit=30&offset=' + this.data.entries.length)
      this.setData({ entries: this.data.entries.concat(rows.entries.map(present)), more: rows.entries.length === 30 })
    } catch (e) { ui.toast(e.message) }
    finally { this.loading = false }
  },
  async verify() {
    const pending = wx.getStorageSync(this.key)
    if (!pending || !pending.id) return
    const r = await remote.fetchData('/wallet/recharges/' + encodeURIComponent(pending.id))
    if (r.state === 'closed') {
      wx.removeStorageSync(this.key)
      this.setData({ pending: false })
      ui.toast('上笔交易已关闭，可以重新充值')
      return true
    }
    if (r.state !== 'paid') {
      ui.toast('尚未到账，已付款请稍后刷新')
      return false
    }
    wx.removeStorageSync(this.key)
    await this.refresh()
    ui.toast('余额已到账')
    return true
  },
  async confirmPayment() {
    if (this.data.busy) return
    this.setData({ busy: true })
    try { await this.verify() } catch (err) { ui.toast(err.message) }
    finally { this.setData({ busy: false }) }
  },
  recharge() {
    if (this.data.busy || !this.data.enabled) return
    wx.showModal({
      title: '确认充值 ¥' + this.data.recharge + '？',
      content: '预计到账 ¥' + this.data.credit + '，仅用于本水站消费。',
      confirmText: '微信支付', confirmColor: '#087af6',
      success: res => { if (res.confirm) this.begin() }
    })
  },
  async begin() {
    if (this.data.busy || !this.data.enabled) return
    this.setData({ busy: true })
    try {
      const data = { amount: this.offer.recharge, credit: this.offer.credit }
      let pending = wx.getStorageSync(this.key)
      if (pending && pending.id && await this.verify()) return
      if (!pending || pending.amount !== data.amount || pending.credit !== data.credit) {
        pending = { ...data, key: remote.attemptKey() }
        wx.setStorageSync(this.key, pending)
      }
      const result = await remote.fetchData('/wallet/recharges', { method: 'POST', data, key: pending.key })
      pending.id = result.recharge.id
      wx.setStorageSync(this.key, pending)
      this.setData({ pending: true })
      if (result.payment) await pay(result.payment)
      await this.verify()
    } catch (e) { ui.toast(e.message) }
    finally { this.setData({ busy: false }) }
  }
})
