const share = require('./lib/share')
const remote = require('./lib/remote')
const alerts = require('./lib/staff-alerts')
App({
  onShow(options) {
    if (options && options.query) share.remember(options.query)
    alerts.start(remote.visit())
  },
  onHide() { alerts.stop() },
  globalData: {
    // Only the mock environment stores data locally. No identity or location permission is needed.
    name: '清屿送水'
  }
})
