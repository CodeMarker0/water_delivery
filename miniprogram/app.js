const share = require('./lib/share')
const remote = require('./lib/remote')
App({
  onShow(options) {
    if (options && options.query) share.remember(options.query)
    remote.visit()
  },
  globalData: {
    // Only the mock environment stores data locally. No identity or location permission is needed.
    name: '清屿送水'
  }
})
