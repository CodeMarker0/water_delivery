const { normalized, validationError } = require('../../lib/address')
const store = require('../../lib/store')
const ui = require('../../lib/ui')
const remote = require('../../lib/remote')

Page({
  data: {
    form: { name: '', phone: '', area: '', room: '', tag: '' },
    tags: ['家', '公司', '学校'], isDefault: false, editing: false, only: false
  },
  back: ui.back,
  onUnload() { this.closed = true },
  onLoad(query) {
    const { addresses } = store.read()
    const existing = addresses.find(a => a.id === query.id)
    const only = addresses.length === 0 || (addresses.length === 1 && !!existing)
    this.setData({
      nav: ui.metrics(), form: existing || this.data.form, editing: !!existing, only, online: remote.enabled(),
      title: existing ? '编辑地址' : '新增地址', pick: query.pick === '1',
      isDefault: only || (!!existing && existing.id === addresses[0].id)
    })
  },
  field(event) {
    const key = event.currentTarget.dataset.field
    this.setData({ form: { ...this.data.form, [key]: event.detail.value } })
  },
  tag(event) {
    const tag = event.currentTarget.dataset.tag
    const { form } = this.data
    this.setData({ form: { ...form, tag: tag === form.tag ? '' : tag } })
  },
  toggle(event) {
    if (!this.data.only) this.setData({ isDefault: event.detail.value })
  },
  async save() {
    const { form, pick, isDefault, online, saving } = this.data
    if (saving) return
    const address = normalized(form)
    const error = validationError(address)
    if (error) return ui.toast(error)
    if (online) {
      this.setData({ saving: true })
      try {
        await remote.putAddress(form.id, address, isDefault, pick)
      } catch (error) {
        this.setData({ saving: false })
        return ui.toast(error.message)
      }
    } else {
      address.id = form.id || 'a' + Date.now()
      if (!store.putAddress(address, isDefault, pick)) return
    }
    if (!this.closed) wx.navigateBack({ delta: pick ? 2 : 1 })
  },
  remove() {
    if (this.data.saving) return
    ui.ask('删除这个地址？', '已提交的订单不受影响。', '删除', async () => {
      if (!this.data.online) return store.removeAddress(this.data.form.id) && ui.back()
      this.setData({ saving: true })
      try {
        await remote.deleteAddress(this.data.form.id)
        if (!this.closed) ui.back()
      } catch (error) {
        ui.toast(error.message)
        this.setData({ saving: false })
      }
    })
  }
})
