const catalog = require('./catalog')
const store = require('./store')
const ui = require('./ui')
const sheet = require('./sheet')
const remote = require('./remote')
const share = require('./share')

function initialShop(hasTab) {
  return {
    hasTab, cart: {}, bag: catalog.summarize({}), sheet: '', selected: null,
    quantity: 1, limit: catalog.limit
  }
}

const shop = {
  ...sheet,
  back: ui.back,
  noop: ui.noop,
  onShareAppMessage() {
    return share.shareFor(this.data.sheet === 'product' && this.data.selected ? this.data.selected.id : '')
  },

  refreshShop() {
    const { cart } = store.read()
    const catalogOnly = remote.catalogOnly()
    const bag = catalog.summarize(catalogOnly ? {} : cart)
    this.setData({ cart, bag, catalogOnly, limit: catalog.limit })
    if (!bag.count && this.data.sheet === 'bag') this.closeSheet()
  },

  imageError(event) {
    const { id, cover } = event.currentTarget.dataset
    if (!catalog.useBundledImage(id, !!cover)) return
    if (cover) return this.setData({ covers: catalog.covers.slice() })
    const list = this.data.list.map(p => catalog.product(p.id) || p)
    const selected = this.data.selected
    this.setData({ list, selected: selected && catalog.product(selected.id) })
    this.refreshShop()
  },

  inspect(event) {
    this.showSheet('product', { selected: catalog.product(event.currentTarget.dataset.id), quantity: 1 })
  },

  openBag() {
    this.showSheet('bag')
  },

  clearBag() {
    ui.ask('清空购物袋？', '已选商品将全部移除。', '清空', () => {
      if (store.emptyCart()) this.refreshShop()
    })
  },

  adjust(event) {
    const { id, delta } = event.currentTarget.dataset
    const change = Number(delta)
    if (this.data.sheet === 'product') {
      const value = this.data.quantity + change
      if (value > catalog.limitFor(id)) {
        if (catalog.limitFor(id) < catalog.limit) ui.toast(catalog.stockMessage(catalog.product(id)))
        return
      }
      if (value > 0 && value <= catalog.limit) this.setData({ quantity: value })
      return
    }
    if (store.updateCart(id, change)) this.refreshShop()
  },

  addSelected() {
    const { selected, quantity } = this.data
    if (store.updateCart(selected.id, quantity)) {
      this.closeSheet()
      this.refreshShop()
    }
  },

  buyNow(event) {
    if (this.data.catalogOnly) return this.inspect(event)
    const { id } = event.currentTarget.dataset
    const p = catalog.product(id)
    if (!p || p.soldOut) return ui.toast('该商品已售罄')
    const single = this.data.sheet === 'product'
    const qty = single ? this.data.quantity : 1
    if (single) this.closeSheet()
    ui.go('checkout', '?buy=' + id + '&qty=' + qty)
  },

  checkout() {
    if (this.data.catalogOnly) return
    if (this.data.bag.shortage) {
      this.openBag()
      return ui.toast(this.data.bag.shortage)
    }
    if (this.data.sheet) this.closeSheet()
    if (this.data.bag.count) ui.go('checkout', '?source=cart')
  }
}

module.exports = { initialShop, shop }
