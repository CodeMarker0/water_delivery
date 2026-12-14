const store = require('../../lib/store')
const ui = require('../../lib/ui')
const remote = require('../../lib/remote')

Page({
  data: { list: [], pick: false },
  back: ui.back,
  onLoad(query) {
    const pick = query.pick === '1'
    this.setData({ nav: ui.metrics(), pick, title: pick ? '选择收货地址' : '收货地址' })
  },
  onShow() {
    this.renderList()
    if (remote.enabled()) {
      remote.addresses().then(() => this.renderList()).catch(error => ui.toast(error.message))
    }
  },
  renderList() {
    const active = store.currentAddress()
    const list = store.read().addresses.map((a, index) => ({
      ...a, masked: store.mask(a.phone), isDefault: index === 0, active: active && a.id === active.id
    }))
    this.setData({ list, emptyList: list.length === 0 })
  },
  select(event) {
    if (!this.data.pick) return this.edit(event)
    store.selectAddress(event.currentTarget.dataset.id)
    ui.back()
  },
  edit(event) {
    const id = event.currentTarget.dataset.id || ''
    ui.go('edit-address', '?id=' + id + '&pick=' + (this.data.pick ? 1 : 0))
  }
})
