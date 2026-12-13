const store = require('../../lib/store')
const { summarize, limit, step, product, depositAmount } = require('../../lib/catalog')
const { deliveryDays, findSlot } = require('../../lib/time')
const ui = require('../../lib/ui')
const sheet = require('../../lib/sheet')
const remote = require('../../lib/remote')
const catalog = require('../../lib/catalog')

Page({
  data: {
    sheet: '', items: {}, bill: summarize({}), note: '', draft: '',
    days: [], day: 0, slot: {}, address: null, sending: false, depositAmount, limit,
    suggestions: ['送前请电话联系', '到了请敲门', '请放门口']
  },
  ...sheet,
  back: ui.back,
  onUnload() { this.closed = true },
  noop: ui.noop,

  onLoad(query) {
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
    this.setData({ loading: true, error: '' })
    try {
      const days = await remote.loadCatalog()
      await remote.addresses()
      const slot = findSlot(days, this.data.slot.id) || days[0].slots[0]
      const { items, bill } = this.data
      const updated = summarize(items, bill.returns)
      if (Object.keys(items).length !== updated.lines.length) throw new Error('商品已下架，请返回重新选择')
      this.setData({
        days, slot, bill: updated, address: store.currentAddress(), loading: false,
        limit: catalog.limit, depositAmount: catalog.depositAmount
      })
    } catch (error) {
      this.setData({ loading: false, error: error.message })
    }
  },

  chooseAddress() { if (!this.data.sending) ui.go('address', '?pick=1') },
  goHome() { ui.tab('home') },

  imageError(event) {
    const { id } = event.currentTarget.dataset
    const { bill } = this.data
    const line = bill.lines.find(item => item.id === id)
    if (!line || !line.image.startsWith('https://')) return
    const lines = bill.lines.map(item => item === line ? { ...item, image: catalog.imageFor(id) } : item)
    this.setData({ bill: { ...bill, lines } })
  },

  adjust(event) {
    if (this.data.sending) return
    const { id, delta } = event.currentTarget.dataset
    const { bill, items } = this.data
    const amount = Number(delta)
    if (id === 'returns') {
      this.setData({ bill: summarize(items, bill.returns + amount) })
      return
    }
    const qty = items[id] + amount
    if (qty < 1 || qty > limit) return
    const updated = step(items, id, amount)
    this.setData({ items: updated, bill: summarize(updated, bill.returns) })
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
    if (slot) this.setData({ slot, sheet: '' })
  },

  depositInfo() { this.showSheet('deposit') },
  editNote() { if (!this.data.sending) this.showSheet('note', { draft: this.data.note }) },
  changeNote(event) { this.setData({ draft: event.detail.value }) },
  useNote(event) { this.setData({ draft: event.currentTarget.dataset.text }) },
  saveNote() { this.setData({ note: this.data.draft.trim(), sheet: '' }) },

  async submit() {
    const { sending, address, items, slot, bill, note, fromCart, online, loading, error } = this.data
    if (sending || loading || error || !bill.count) return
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
