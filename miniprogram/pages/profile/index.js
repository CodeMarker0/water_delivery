const ui = require('../../lib/ui')
const store = require('../../lib/store')
const sheet = require('../../lib/sheet')
const api = require('../../lib/api')
const remote = require('../../lib/remote')
const catalog = require('../../lib/catalog')
const share = require('../../lib/share')
const { pad } = require('../../lib/time')
const { depositAmount } = require('../../lib/catalog')
const { openHour, closeHour, prepMinutes, acceptDelay } = require('../../lib/rules')
const sources = { demo: '离线体验', local: '本机联调', production: '线上水站' }

const help = {
  delivery: {
    title: '配送说明',
    paragraphs: [
      '每天 ' + pad(openHour) + ':00 至 ' + pad(closeHour) + ':00 提供配送。营业时段内可选尽快送达，预计约 ' + prepMinutes + ' 分钟，也可以预约未来两天的时段。',
      '本店免配送费，送达后付款。请填写楼栋和门牌号，如有门禁，可在订单备注中告诉配送员。'
    ]
  },
  deposit: {
    title: '押金与退桶',
    paragraphs: [
      '清屿 18.9L 使用循环桶，每个桶押金 ' + depositAmount + ' 元。下单时填写可交回的同款空桶数量，只为新增的桶付押金。',
      '例如，订两桶水并交回一个空桶，需付两桶水费和一个桶的押金。如不再订水，可联系水站退桶退押金。',
      '其余一次性包装无需押金。'
    ]
  },
  about: {
    title: '关于清屿送水',
    paragraphs: [
      '这是微信小程序的本地体验版。商品、价格、配送范围和账户信息均为演示数据。',
      '提交订单不会实际扣款或通知水站。选择尽快送达后，订单会在约 ' + (acceptDelay / 1000) + ' 秒后模拟进入配送中，可在订单详情中确认收货。',
      '地址、购物袋和订单只保存到当前设备。'
    ]
  }
}

Page({
  data: {
    profile: store.profile, initial: store.profile.name.charAt(0), masked: store.mask(store.profile.phone),
    sheet: '', hasTab: true, info: null, count: 0, active: 0, member: null,
    items: [
      { title: '配送说明', id: 'delivery', icon: 'truck' },
      { title: '押金与退桶', id: 'deposit', icon: 'recycle' },
      { title: '关于清屿送水', id: 'about', icon: 'info' }
    ]
  },
  ...sheet,
  noop: ui.noop,
  onLoad() { this.setData({ nav: ui.metrics(), canSwitch: api.canSwitch() }) },
  async onShow() {
    this.showProfile()
    this.setData({ member: null })
    if (remote.enabled()) {
      try {
        if (await remote.canOrder()) {
          const [info] = await Promise.all([remote.me(), remote.addresses(), remote.orders()])
          const { member, coupons } = info
          this.setData({ member, balance: catalog.money(member.principal + member.gift), couponCount: coupons.length })
        }
        this.showProfile()
      } catch (error) { ui.toast(error.message) }
    }
  },
  showProfile() {
    const { orders, addresses } = store.read()
    const online = remote.enabled()
    const catalogOnly = remote.catalogOnly()
    const account = online ? store.currentAddress() : store.profile
    const name = catalogOnly ? '清屿送水' : (account ? account.name : '我的账户')
    this.setData({
      online, catalogOnly, source: sources[api.mode()], profile: { name }, initial: name.charAt(0),
      masked: catalogOnly ? '暂未开放下单' : (account ? store.mask(account.phone) : '请添加收货地址'),
      count: addresses.length, active: orders.filter(item => store.present(item).active).length
    })
  },
  chooseService() {
    if (this.data.switching || !api.canSwitch()) return
    const keys = Object.keys(sources)
    wx.showActionSheet({
      itemList: keys.map(key => sources[key]),
      success: ({ tapIndex }) => this.changeService(keys[tapIndex])
    })
  },
  async changeService(next) {
    if (!next || next === api.mode() || this.data.switching) return
    this.setData({ switching: true })
    try {
      await api.switchMode(next)
      catalog.resetProducts()
      wx.reLaunch({ url: '/pages/home/index' })
    } catch (error) {
      ui.toast(error.message)
    } finally {
      this.setData({ switching: false })
    }
  },
  orders() { ui.tab('orders') },
  addresses() { ui.go('address') },
  copyCode() { if (this.data.member) wx.setClipboardData({ data: this.data.member.code }) },
  wallet(event) { ui.go('wallet', '?tab=' + event.currentTarget.dataset.tab) },
  work() { if (this.data.member && this.data.member.role !== 'customer') ui.go('work') },
  onShareAppMessage() { return share.shareFor() },
  help(event) {
    if (event.currentTarget.dataset.id === 'about' && this.data.online) {
      return this.showSheet('help', { info: {
        title: '关于清屿送水',
        paragraphs: this.data.catalogOnly ? ['目前可浏览商品，暂未开放下单。'] :
          ['地址和订单由水站服务保存，购物袋保存在当前设备。', '提交后可在「我的订单」查看水站接单和配送进度。']
      } })
    }
    this.showSheet('help', { info: help[event.currentTarget.dataset.id] })
  }
})
