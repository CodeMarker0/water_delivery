const { normalized, validationError } = require('../../lib/address')
const { parseAddress } = require('../../lib/parse-address')
const map = require('../../lib/destination')
const store = require('../../lib/store')
const ui = require('../../lib/ui')
const remote = require('../../lib/remote')

Page({
  data: {
    form: { name: '', phone: '', area: '', room: '', tag: '' },
    tags: ['家', '公司', '学校'], isDefault: false, editing: false, only: false,
    canUsePhone: false, gettingPhone: false, paste: '', pasteStatus: '', canUndo: false, pasting: false
  },
  back: ui.back,
  onUnload() { this.closed = true },
  onLoad(query) {
    this.phoneEdits = 0
    const { addresses } = store.read()
    const existing = addresses.find(a => a.id === query.id)
    this.hadLocation = !!(existing && existing.location)
    this.pointArea = this.hadLocation ? existing.area.trim() : ''
    this.edits = 0
    const only = addresses.length === 0 || (addresses.length === 1 && !!existing)
    this.setData({
      nav: ui.metrics(), canPin: !!wx.createMapContext, form: existing || this.data.form, editing: !!existing, only, online: remote.enabled(),
      canUsePhone: !!(remote.phoneEnabled() && wx.canIUse && wx.canIUse('button.open-type.getPhoneNumber')),
      title: existing ? '编辑地址' : '新增地址', pick: query.pick === '1',
      isDefault: only || (!!existing && existing.id === addresses[0].id)
    })
  },
  field(event) {
    const key = event.currentTarget.dataset.field
    if (key === 'phone') this.phoneEdits++
    const form = { ...this.data.form, [key]: event.detail.value }
    if (key === 'area' && form.location && this.pointArea && form.area.trim() !== this.pointArea) {
      delete form.location
      ui.toast('所在地址已改变，请重新标点')
    }
    this.changed(form)
  },
  anchorPoint() {
    const form = this.data.form
    if (form.location && !this.pointArea) this.pointArea = form.area.trim()
  },
  changed(form) {
    this.edits++
    this.previous = null
    this.setData({ form, canUndo: false, pasteStatus: '' })
  },
  pasteInput(event) {
    const value = event.detail.value
    const inserted = value.length - this.data.paste.length
    this.setData({ paste: value, pasteStatus: '' })
    if (inserted > 10) this.identify(value)
  },
  readPaste() {
    if (this.data.pasting || this.data.saving) return
    if (this.data.paste.trim()) return this.identify(this.data.paste)
    if (!wx.getClipboardData) return ui.toast('请长按输入框粘贴')
    const edits = this.edits
    this.setData({ pasting: true })
    wx.getClipboardData({
      success: ({ data }) => {
        if (!this.closed && !this.data.saving && this.edits === edits) this.identify(data)
      },
      fail: () => { if (!this.closed) ui.toast('请长按输入框手动粘贴') },
      complete: () => { if (!this.closed) this.setData({ pasting: false }) }
    })
  },
  identify(value) {
    if (this.closed || this.data.saving) return
    const { fields, error } = parseAddress(value)
    if (error) return this.setData({ pasteStatus: error, canUndo: false })
    const form = { ...this.data.form, ...fields }
    if (fields.area && fields.area !== this.data.form.area) {
      if (this.pointArea) delete form.location
      if (!fields.room) form.room = ''
    }
    this.previous = this.data.form
    this.edits++
    if (fields.phone) this.phoneEdits++
    const names = { name: '姓名', phone: '手机', area: '地址', room: '门牌' }
    const summary = ['name','phone','area','room'].filter(key => fields[key]).map(key => names[key]).join('、')
    const hint = !form.room && fields.area ? '请补充楼栋门牌' : '请核对后保存'
    this.setData({ form, paste: '', pasteStatus: '已填入' + summary + '，' + hint, canUndo: true })
  },
  undo() {
    if (this.previous && !this.data.saving) { this.phoneEdits++; this.changed(this.previous) }
  },
  pin() {
    if (this.data.saving) return
    const { location, area } = this.data.form
    map.pick({ point: location, center: remote.mapCenter(), label: area }, ({ point, label }) => {
      if (this.closed) return
      const form = { ...this.data.form, location: point }
      if (!form.area && label && label.length <= 40) form.area = label
      this.pointArea = form.area.trim()
      this.changed(form)
    })
  },
  clearPin() {
    if (this.data.saving) return
    const form = { ...this.data.form }
    delete form.location
    this.pointArea = ''
    this.changed(form)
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
      this.changed({ ...this.data.form, phone })
    } catch (error) {
      if (!this.closed && edits === this.phoneEdits) ui.toast('微信取号未成功，请手动输入')
    } finally { if (!this.closed) this.setData({ gettingPhone: false }) }
  },
  tag(event) {
    const tag = event.currentTarget.dataset.tag
    const { form } = this.data
    this.changed({ ...form, tag: tag === form.tag ? '' : tag })
  },
  toggle(event) {
    if (!this.data.only) this.setData({ isDefault: event.detail.value })
  },
  async save() {
    const { form, pick, isDefault, online, saving } = this.data
    if (saving || this.data.gettingPhone || this.data.pasting) return
    const address = normalized(form)
    const error = validationError(address)
    if (error) return ui.toast(error)
    if (online) {
      this.setData({ saving: true })
      try {
        if (this.hadLocation && !address.location) address.removeLocation = true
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
