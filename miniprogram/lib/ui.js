function metrics() {
  const win = wx.getWindowInfo ? wx.getWindowInfo() : wx.getSystemInfoSync()
  const status = win.statusBarHeight || 20
  const menu = wx.getMenuButtonBoundingClientRect && wx.getMenuButtonBoundingClientRect()
  const hasMenu = menu && menu.height && menu.top >= status
  const bar = hasMenu ? menu.height + (menu.top - status) * 2 : 44
  const width = win.windowWidth
  const total = status + bar
  const usable = (hasMenu ? menu.left : width - 96) - 12 - Math.ceil(width * 37 / 750)
  return { status, bar, total, usable, width }
}

function go(page, query = '') {
  wx.navigateTo({ url: '/pages/' + page + '/index' + query })
}

function tab(page) {
  wx.switchTab({ url: '/pages/' + page + '/index' })
}

function back() {
  if (getCurrentPages().length > 1) wx.navigateBack()
  else tab('home')
}

function toast(title) {
  wx.showToast({ title, icon: 'none', duration: 1700 })
}

function ask(title, content, confirmText, action) {
  wx.showModal({
    title, content, confirmText, cancelText: '再想想', confirmColor: '#e43e36',
    success(result) { if (result.confirm) action() }
  })
}

function noop() {}

module.exports = { metrics, go, tab, back, toast, ask, noop }
