const ui = require('../../lib/ui')
const { point } = require('../../lib/destination')
const places = require('../../lib/places')
const native = require('../../lib/native-location')
const remote = require('../../lib/remote')
const country = { latitude: 35.8, longitude: 104.1, scale: 3 }

Page({
  data: { title: '地图标点', ...country, finding: true, keyword: '', results: [], count: 0, locating: false, station: false, staff: false, existing: false, enabled: false, busy: false, hint: '请先放大到所在街区' },
  back: ui.back,
  onLoad() {
    this.setData({ nav: ui.metrics() })
    this.channel = this.getOpenerEventChannel && this.getOpenerEventChannel()
    if (this.channel && this.channel.on) this.channel.on('begin', info => this.start(info))
  },
  start(info = {}) {
    const existing = point(info.point)
    const center = point(info.center)
    const station = !!info.station
    this.job = info.job
    const label = info.label || ''
    const region = !existing && !station && places.infer(label, center)
    const start = existing || point(region) || center || country
    const scale = existing ? (station ? 13 : 17) : region ? region.scale : center ? 13 : country.scale
    const baseLabel = existing ? '原有标点' : region ? '地址估算 · ' + region.label : center ? '水站常用区域' : ''
    const finding = !existing && !region && !center
    this.base = { ...start, scale, baseLabel, finding }
    this.estimate = existing ? null : point(start)
    this.selection = null
    this.setData({
      ...this.base, title: station ? '默认地图中心' : this.job ? '确认配送点' : '地图标点', existing: !!existing,
      station, label, staff: !!this.job, regionName: '', enabled: false, canChoose: !!native.choose,
      canLocate: !!native.nearby, keyword: '', results: [], count: 0
    }, () => this.attachMap())
    this.describe(scale)
  },
  onReady() { this.attachMap() },
  attachMap() {
    if (!this.closed && !this.data.finding && wx.createMapContext) this.map = wx.createMapContext('destination', this)
  },
  openFinder() {
    if (this.data.busy || this.data.locating) return
    clearTimeout(this.refreshTimer)
    this.readScale = null
    this.setData({ finding: true, keyword: '', results: [], count: 0, error: '' })
  },
  search(e) {
    const keyword = e.detail.value
    const results = places.search(keyword)
    this.setData({ keyword, results, count: results.length })
  },
  selectPlace(e) {
    if (this.data.locating) return
    const region = this.data.results.find(r => r.code === e.currentTarget.dataset.code)
    if (region) this.showPosition(region, region.scale, '已选区域 · ' + region.label)
  },
  browse() {
    if (this.data.locating) return
    this.setData({ finding: false, error: '' }, () => this.attachMap())
  },
  showPosition(location, scale, baseLabel, selection = null) {
    if (this.closed) return
    const target = point(location)
    if (!target) return this.unavailable('暂时无法确定位置，可搜索城市或区县')
    this.selection = selection
    this.estimate = selection ? null : target
    this.setData({ ...target, finding: false, locating: false, scale, baseLabel, error: '', regionName: selection ? selection.name : '' },
      () => this.attachMap())
    this.describe(scale)
    this.refreshScale()
  },
  unavailable(message) {
    if (!this.closed) this.setData({ error: message, locating: false })
  },
  locationError(err, scope) {
    if (this.closed) return
    const msg = String(err && err.errMsg || '')
    if (/cancel/i.test(msg)) return this.unavailable('')
    this.unavailable('微信定位暂不可用，可搜索城市或区县后手动标点')
    if (wx.getSetting) wx.getSetting({ success: res => {
      if (this.closed || !res.authSetting || res.authSetting[scope] !== false) return
      this.setData({ denied: true, error: '未获位置授权，仍可手动标点' })
    } })
  },
  locationSettings() {
    if (wx.openSetting) wx.openSetting({ success: () => {
      if (!this.closed) this.setData({ denied: false, error: '' })
    } })
  },
  // Both calls are made only from an explicit user tap. Automatic lookup
  // uses the text index and never requests phone location.
  locate() {
    if (this.data.locating || this.data.busy || !native.nearby) return
    this.setData({ locating: true, denied: false, error: '' })
    native.nearby({ type: 'gcj02',
      success: result => this.showPosition(result, 14, '当前位置附近 · 请核对楼栋'),
      fail: err => this.locationError(err, 'scope.userFuzzyLocation')
    })
  },
  choose() {
    if (this.data.locating || this.data.busy || !native.choose) return
    this.setData({ locating: true, denied: false, error: '' })
    // Without a supplied center WeChat opens its native nearby picker.
    const center = this.data.scale > 7 ? point(this.data) : null
    native.choose({
      ...(center || {}),
      success: res => {
        const p = point(res)
        if (!p) return this.unavailable('未选中地点，请重新选择')
        const name = String(res.name || res.address || '').slice(0, 40)
        this.showPosition(p, 17, '微信选点 · 请核对入口', { ...p, name })
      },
      fail: err => this.locationError(err, 'scope.userLocation')
    })
  },
  onUnload() { this.closed = true; clearTimeout(this.refreshTimer) },
  describe(scale) {
    const enabled = scale >= (this.data.station ? 10 : 15)
    const hint = enabled ? '拖动地图，将图钉对准' + (this.data.station ? '常用配送区域' : '收货楼栋或附近入口') : '请先放大到' + (this.data.station ? '配送城市' : '收货街区')
    if (this.data.enabled !== enabled || this.data.hint !== hint) this.setData({ enabled, hint })
  },
  moved(e) {
    if (this.data.finding || !this.map || this.closed || e.type === 'begin' || e.detail && e.detail.type === 'begin') return
    this.refreshScale()
  },
  // During animated zoom, native maps may initially report the old scale.
  refreshScale() {
    clearTimeout(this.refreshTimer)
    const generation = this.readScale = {}
    this.refreshTimer = setTimeout(() => {
      if (this.closed || !this.map || this.data.busy) return
      this.map.getScale({ success: r => {
        if (!this.closed && this.readScale === generation) this.describe(r.scale)
      } })
    }, 550)
  },
  focus(e) {
    const pin = point(e.detail)
    if (!pin || this.data.busy || this.data.locating) return
    const name = e.detail.name || ''
    this.selection = name ? { ...pin, name } : null
    this.estimate = null
    const target = this.data.station ? 13 : 17
    const move = scale => {
      if (this.closed) return
      this.setData({ ...pin, scale, regionName: name })
      this.describe(scale)
      this.refreshScale()
    }
    if (name || !this.map) return move(target)
    this.map.getScale({ success: r => move(Math.max(r.scale, Math.min(target, r.scale + 3))) })
  },
  zoom(e) {
    if (!this.map) this.attachMap()
    if (!this.map || this.data.busy) return
    const delta = Number(e.currentTarget.dataset.delta)
    this.map.getScale({ success: result => this.map.getCenterLocation({ success: center => {
      if (this.closed || !point(center)) return
      const scale = Math.max(3, Math.min(20, result.scale + delta))
      this.setData({ ...point(center), scale })
      this.describe(scale)
      this.refreshScale()
    } }) })
  },
  reset() {
    this.selection = null
    this.estimate = this.data.existing ? null : point(this.base)
    this.setData({ ...(this.base || country), keyword: '', results: [], count: 0, error: '', regionName: '' }, () => this.attachMap())
    this.describe(this.data.scale)
    this.refreshScale()
  },
  save() {
    if (!this.map) this.attachMap()
    if (!this.map || this.data.busy || this.data.locating || this.data.finding) return
    const error = () => {
      if (!this.closed) { this.setData({ busy: false }); ui.toast('未能获取标点，请稍后重试') }
    }
    this.setData({ busy: true })
    this.map.getScale({ success: ({ scale }) => {
      if (this.closed) return
      this.describe(scale)
      if (!this.data.enabled) { this.setData({ busy: false }); return ui.toast(this.data.hint) }
      this.map.getCenterLocation({ success: location => {
        if (this.closed) return
        const pin = point(location)
        if (!pin || !this.channel || !this.channel.emit) return error()
        // Zooming alone must not turn an area centroid or a coarse
        // device location into an exact destination.
        const from = this.estimate
        if (from && Math.abs(pin.latitude - from.latitude) < 0.00002 && Math.abs(pin.longitude - from.longitude) < 0.00002) {
          this.setData({ busy: false })
          return ui.toast('请先拖动地图或点选具体地点')
        }
        const poi = this.selection
        const label = poi && Math.abs(pin.latitude - poi.latitude) < 0.00025 && Math.abs(pin.longitude - poi.longitude) < 0.00025 ? poi.name : ''
        if (this.job) return this.saveJob(pin)
        this.channel.emit('chosen', { point: pin, label })
        ui.back()
      }, fail: error })
    }, fail: error })
  },
  async saveJob(location) {
    try {
      await remote.fetchData('/staff/orders/' + encodeURIComponent(this.job.id) + '/destination', {
        method: 'PUT', data: { location, version: this.job.version }
      })
      if (!this.closed) { ui.toast('已保存本单配送点'); ui.back() }
    } catch (err) {
      if (this.closed) return
      this.setData({ busy: false })
      if ([403,404,409].includes(err.status)) {
        wx.showModal({ title: '订单已更新', content: '请返回工作台核对配送任务。', showCancel: false, success: () => ui.back() })
      } else ui.toast(err.message)
    }
  }
})
