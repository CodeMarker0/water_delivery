const { categories, products, covers, product } = require('../../lib/catalog')
const share = require('../../lib/share')
const { initialShop, shop } = require('../../lib/shop')
const { currentAddress } = require('../../lib/store')
const { metrics, go } = require('../../lib/ui')
const { deliveryDays } = require('../../lib/time')
const remote = require('../../lib/remote')

Page({
  data: {
    ...initialShop(true),
    categories, covers, list: products, hasCovers: covers.length > 0, multipleCovers: covers.length > 1,
    pageVisible: false, emptyList: false, category: '全部', slide: 0, solid: false
  },
  ...shop,
  onLoad(options = {}) {
    share.remember(options)
    this.sharedSKU = options.sku || ''
    if (wx.showShareMenu) wx.showShareMenu({ menus: ['shareAppMessage', 'shareTimeline'] })
    const nav = metrics()
    const inset = Math.max(0, Math.round(nav.total + 6 - nav.width * .215))
    this.setData({ nav, inset })
  },
  onShareTimeline: share.timeline,
  onShow() {
    this.setData({ pageVisible: true })
    if (remote.enabled()) return this.loadShop()
    this.renderShop(deliveryDays())
  },
  onHide() {
    this.request = null
    this.setData({ pageVisible: false })
  },
  onUnload() { this.request = null },
  async loadShop() {
    const request = this.request = {}
    this.setData({ error: '', loading: !this.data.address && !this.data.ready })
    try {
      const days = await remote.loadCatalog()
      if (this.request !== request) return
      this.renderShop(days)
      // Retry a failed background sign-in on a later visit to the storefront.
      // Catalog-only and offline users never create a customer account.
      if (!remote.catalogOnly()) remote.visit(false).then(async signedIn => {
        if (!signedIn || this.request !== request) return
        await remote.addresses()
        if (this.request === request) this.setData({ address: currentAddress() })
      }).catch(() => {})
    } catch (error) {
      if (this.request === request) this.setData({ loading: false, error: error.message })
    }
  },
  renderShop(days) {
    const first = days[0]
    const slot = first.slots[0]
    const estimate = slot.id === 'soon' ? slot.hint + '送达' : '可约' + first.name + ' ' + slot.label.slice(0, 5)
    const category = this.data.category
    const list = products.filter(p => category === '全部' || p.category === category)
    this.setData({
      address: currentAddress(), estimate, loading: false, ready: true, error: '',
      covers: covers.slice(), hasCovers: covers.length > 0, multipleCovers: covers.length > 1,
      list, emptyList: list.length === 0,
      slide: Math.max(0, Math.min(this.data.slide, covers.length - 1))
    })
    this.refreshShop()
    if (this.sharedSKU) {
      const selected = product(this.sharedSKU)
      this.sharedSKU = ''
      if (selected) this.showSheet('product', { selected, quantity: 1 })
      else wx.showToast({ title: '此商品已下架', icon: 'none' })
    }
  },
  onPageScroll({ scrollTop }) {
    const { nav, inset } = this.data
    const solid = scrollTop > 16
    const stuck = scrollTop >= (nav.width * 688 / 750 + inset - nav.total - 1)
    if (solid !== this.data.solid || stuck !== this.data.stuck) this.setData({ solid, stuck })
  },
  chooseAddress() { if (!this.data.catalogOnly) go('address', '?pick=1') },
  search() { go('search') },
  changeSlide(event) { this.selectSlide(event.detail.current) },
  jumpSlide(event) { this.selectSlide(Number(event.currentTarget.dataset.index)) },
  selectSlide(index) {
    if (Number.isInteger(index) && index >= 0 && index < this.data.covers.length && index !== this.data.slide) {
      this.setData({ slide: index })
    }
  },
  filter(event) {
    const category = event.currentTarget.dataset.name
    const list = products.filter(p => category === '全部' || p.category === category)
    this.setData({ category, list, emptyList: list.length === 0 })
  }
})
