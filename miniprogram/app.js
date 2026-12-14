const share = require('./lib/share')
App({
  onShow(options) {
    if (options && options.query) share.remember(options.query)
  },
  globalData: {
    // Only the mock environment stores data locally. No identity or location permission is needed.
    name: '清屿送水'
  }
})
