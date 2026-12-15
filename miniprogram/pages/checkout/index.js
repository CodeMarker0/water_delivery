const store = require('../../lib/store')
const { summarize, limit, step, product, depositAmount } = require('../../lib/catalog')
const { deliveryDays, findSlot } = require('../../lib/time')
const ui = require('../../lib/ui')
const sheet = require('../../lib/sheet')
const remote = require('../../lib/remote')
const catalog = require('../../lib/catalog')
const { computeBill, applyQuote, vouchers } = require('../../lib/benefits')

Page({
  data: {
    sheet: '', items: {}, bill: summarize({}), note: '', draft: '',
    days: [], day: 0, slot: {}, address: null, sending: false, depositAmount, limit,
    coupons: [], couponId: '', useWallet: false, balance: '0',
    suggestions: ['送前请电话联系', '到了请敲门', '请放门口']
  },
  ...sheet,
  back: ui.back,
  onUnload() { this.closed = true },
  noop: ui.noop,

  onLoad(query) {
    this.manualReturns = undefined
    const fromCart = query.source === 'cart'
    const previous = query.again && store.getOrder(query.again)
    let items = {}
    if (fromCart) items = store.read().cart
    else if (previous) items = previous.items
    else if (product(query.buy)) items = step({}, query.buy, Number(query.qty) || 1)
    this.setData({ nav: ui.metrics(), fromCart, items, online: remote.enabled(), bill: summarize(items) })
  },

  onShow() {
    if (this.data.online) return this.synchronize()
    const days = deliveryDays()
    const slot = findSlot(days, this.data.slot.id) || days[0].slots[0]
    this.setData({ address: store.currentAddress(), days, slot })
  },

  async synchronize() {
    this.quoteRequest = null
    this.setData({ loading: true, error: '' })
    try {
      const days = await remote.loadCatalog()
      const [account] = await Promise.all([remote.me(), remote.addresses()])
      this.account = account
      const slot = findSlot(days, this.data.slot.id) || days[0].slots[0]
      const { items } = this.data
      const updated = this.calculate(items)
      if (Object.keys(items).length !== updated.lines.length) throw new Error('商品已下架，请返回重新选择')
      return this.setBill(updated, {
        days, slot, address: store.currentAddress(), loading: false,
        limit: catalog.limit, depositAmount: catalog.depositAmount,
        coupons: vouchers(account.coupons), couponId: updated.couponId, couponCount: account.coupons.length,
        balance: catalog.money(account.member.balance)
      })
    } catch (error) {
      this.setData({ loading: false, error: error.message })
    }
  },

  chooseAddress() { if (!this.data.sending) ui.go('address', '?pick=1') },
  goHome() { ui.tab('home') },

  calculate(items, couponId = this.data.couponId, useWallet = this.data.useWallet) {
    return computeBill(summarize(items, this.manualReturns), this.account, couponId, useWallet)
  },
  async setBill(bill, patch = {}) {
    const request = this.quoteRequest = {}
    this.setData({ ...patch, bill, quoteError: '' })
    if (!bill.needsQuote) return
    const { items, slot } = this.data
    const data = { items, returns: bill.returns, slotId: slot.id, couponId: bill.couponId, useWallet: true }
    try {
      const quote = await remote.fetchData('/orders/quote', { method: 'POST', data })
      if (this.closed || this.quoteRequest !== request) return
      this.setData({ bill: applyQuote(this.data.bill, quote, this.account.member.balance) })
    } catch (error) {
      if (!this.closed && this.quoteRequest === request) this.setData({ quoteError: error.message })
    }
  },
  chooseCoupon() { if (!this.data.sending) this.showSheet('coupon') },
  selectCoupon(event) {
    const id = event.currentTarget.dataset.id || ''
    const bill = this.calculate(this.data.items, id)
    if (id && !bill.couponId) return ui.toast('商品金额未达到使用门槛')
    this.setBill(bill, { couponId: id })
    this.closeSheet()
  },
  toggleWallet(event) {
    if (this.data.sending) return
    const useWallet = event.detail.value
    return this.setBill(this.calculate(this.data.items, this.data.couponId, useWallet), { useWallet })
  },

  imageError(event) {
    const { id } = event.currentTarget.dataset
    const { bill } = this.data
    const line = bill.lines.find(item => item.id === id)
    if (!line || !/^https?:/.test(line.image)) return
    const lines = bill.lines.map(item => item === line ? { ...item, image: catalog.fallbackPhoto(item) } : item)
    this.setData({ bill: { ...bill, lines } })
  },

  adjust(event) {
    if (this.data.sending) return
    const { id, delta } = event.currentTarget.dataset
    const { bill, items } = this.data
    const amount = Number(delta)
    if (id === 'returns') {
      const next = summarize(items, bill.returns + amount)
      if (next.returns !== bill.returns) this.manualReturns = next.returns
      return this.setBill(this.calculate(items))
    }
    const qty = items[id] + amount
    if (qty < 1 || qty > this.data.limit) return
    if (amount > 0 && qty > catalog.limitFor(id)) return ui.toast(catalog.stockMessage(product(id)))
    const updated = step(items, id, amount)
    const next = this.calculate(updated)
    if (this.data.couponId && !next.couponId) ui.toast('未达到门槛，已取消用券')
    return this.setBill(next, { items: updated, couponId: next.couponId || '' })
  },

  chooseTime() {
    if (this.data.sending) return
    const days = this.data.online ? this.data.days : deliveryDays()
    const day = days.findIndex(d => d.slots.some(s => s.id === this.data.slot.id))
    this.showSheet('time', { days, day: Math.max(0, day) })
  },
  changeDay(event) {
    this.setData({ day: Number(event.currentTarget.dataset.index) })
  },
  changeSlot(event) {
    const slot = findSlot(this.data.days, event.currentTarget.dataset.id)
    if (!slot) return
    if (this.data.bill.needsQuote) return this.setBill(this.data.bill, { slot, sheet: '' })
    this.setData({ slot, sheet: '' })
  },

  depositInfo() { this.showSheet('deposit') },
  editNote() { if (!this.data.sending) this.showSheet('note', { draft: this.data.note, noteCount: this.data.note.length }) },
  changeNote(event) { this.setData({ draft: event.detail.value, noteCount: event.detail.value.length }) },
  useNote(event) { this.setData({ draft: event.currentTarget.dataset.text, noteCount: event.currentTarget.dataset.text.length }) },
  saveNote() { this.setData({ note: this.data.draft.trim(), sheet: '' }) },

  async submit() {
    const { sending, address, items, slot, bill, note, fromCart, online, loading, error } = this.data
    if (sending || loading || error || !bill.count || bill.needsQuote) return
    if (bill.shortage) return ui.toast(bill.shortage)
    if (!address) return this.chooseAddress()
    if (!online && !findSlot(deliveryDays(), slot.id)) {
      ui.toast('请重新选择可用时段')
      return this.chooseTime()
    }
    this.setData({ sending: true })
    let order
    if (online) {
      try {
        order = await remote.submit(this)
      } catch (err) {
        this.setData({ sending: false })
        if (err.previous) return wx.showModal({
          title: '上次订单已提交', content: '本次没有重复下单。可先查看上次订单，如需再买请重新确认。', confirmText: '查看订单', cancelText: '留在此页',
          success: res => { if (res.confirm) wx.redirectTo({ url: '/pages/detail/index?id=' + encodeURIComponent(err.previous) }) }
        })
        ui.toast(err.message)
        if (err.status === 409 || err.status === 404) this.synchronize()
        return
      }
      if (this.closed) return
    } else {
      order = store.submit({ items, slot, note, fromCart, returns: bill.returns })
    }
    if (!order) return this.setData({ sending: false })
    wx.redirectTo({
      url: '/pages/detail/index?id=' + order.id + '&new=1',
      fail() { ui.tab('orders') }
    })
  }
})
