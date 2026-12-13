const { initialShop, shop } = require('../../lib/shop')
const { metrics } = require('../../lib/ui')
const { matches } = require('../../lib/catalog')

Page({
  data: {
    ...initialShop(false), word: '', list: [], focused: true,
    suggestions: ['清屿山泉', '农夫山泉', '怡宝', '桶装水', '瓶装水', '抽水器']
  },
  ...shop,
  onLoad() { this.setData({ nav: metrics() }) },
  onShow() { this.refreshShop() },
  input(event) { this.search(event.detail.value) },
  suggest(event) {
    wx.hideKeyboard()
    this.search(event.currentTarget.dataset.word)
  },
  search(word) { this.setData({ word, list: matches(word) }) },
  clear() { this.setData({ word: '', list: [], focused: true }) },
  blur() { this.setData({ focused: false }) }
})
