const { normalized, validationError } = require('../../lib/address')
const store = require('../../lib/store')
const ui = require('../../lib/ui')
const remote = require('../../lib/remote')

Page({
  data: {
    form: { name: '', phone: '', area: '', room: '', tag: '' },
    tags: ['家', '公司', '学校'], isDefault: false, editing: false, only: false,
    canUsePhone: false, gettingPhone: false
  },
  back: ui.back,
  onUnload() { this.closed = true },
  onLoad(query) {
    this.phoneEdits = 0
    const { addresses } = store.read()
    const existing = addresses.find(a => a.id === query.id)
    const only = addresses.length === 0 || (addresses.length === 1 && !!existing)
    this.setData({
      nav: ui.metrics(), form: existing || this.data.form, editing: !!existing, only, online: remote.enabled(),
      canUsePhone: !!(remote.phoneEnabled() && wx.canIUse && wx.canIUse('button.open-type.getPhoneNumber')),
      title: existing ? '编辑地址' : '新增地址', pick: query.pick === '1',
      isDefault: only || (!!existing && existing.id === addresses[0].id)
    })
  },
  field(event) {
    const key = event.currentTarget.dataset.field
    if (key === 'phone') this.phoneEdits++
    this.setData({ form: { ...this.data.form, [key]: event.detail.value } })
  },
  async fillPhone(event) {
    if (this.closed || this.data.saving || this.data.gettingPhone || !this.data.canUsePhone || !remote.phoneEnabled()) return
    const { code, errMsg } = event.detail || {}
    if (!code || errMsg !== 'getPhoneNumber:ok') return ui.toast('可直接手动输入手机号')
    const edits = this.phoneEdits
    this.setData({ gettingPhone: true })
    try {
      const { phone } = await remote.fetchData('/me/phone', { method: 'POST', data: { code } })
      if (this.closed || edits !== this.phoneEdits) return
      if (!/^1[3-9]\d{9}$/.test(phone)) return ui.toast('请手动输入手机号')
      this.setData({ form: { ...this.data.form, phone } })
    } catch (error) {
      if (!this.closed && edits === this.phoneEdits) ui.toast('微信取号未成功，请手动输入')
    } finally { if (!this.closed) this.setData({ gettingPhone: false }) }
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
    if (saving || this.data.gettingPhone) return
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
    if (this.data.saving || this.data.gettingPhone) return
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
