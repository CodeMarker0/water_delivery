const catalog = require('./catalog')
const store = require('./store')
const ui = require('./ui')
const sheet = require('./sheet')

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

  refreshShop() {
    const { cart } = store.read()
    const bag = catalog.summarize(cart)
    this.setData({ cart, bag, limit: catalog.limit })
    if (!bag.count && this.data.sheet === 'bag') this.closeSheet()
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
    const { id } = event.currentTarget.dataset
    const single = this.data.sheet === 'product'
    const qty = single ? this.data.quantity : 1
    if (single) this.closeSheet()
    ui.go('checkout', '?buy=' + id + '&qty=' + qty)
  },

  checkout() {
    if (this.data.sheet) this.closeSheet()
    if (this.data.bag.count) ui.go('checkout', '?source=cart')
  }
}

module.exports = { initialShop, shop }
