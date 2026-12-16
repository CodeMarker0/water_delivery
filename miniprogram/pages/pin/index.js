const ui = require('../../lib/ui')
const { point } = require('../../lib/destination')
const country = { latitude: 35.8, longitude: 104.1, scale: 3 }

Page({
  data: { title: '地图标点', ...country, station: false, existing: false, enabled: false, busy: false, hint: '请先放大到所在街区' },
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
    const start = existing || center || country
    const scale = existing ? (station ? 13 : 17) : center ? 13 : country.scale
    this.base = { ...start, scale }
    this.selection = null
    this.setData({
      ...this.base, title: station ? '默认地图中心' : '地图标点', existing: !!existing,
      station, label: info.label || '', regionName: '', enabled: false
    })
    this.describe(scale)
  },
  onReady() {
    if (wx.createMapContext) this.map = wx.createMapContext('destination', this)
  },
  onUnload() { this.closed = true; clearTimeout(this.refreshTimer) },
  describe(scale) {
    const enabled = scale >= (this.data.station ? 10 : 15)
    const hint = enabled ? '拖动地图，将图钉对准' + (this.data.station ? '常用配送区域' : '收货楼栋或附近入口') : '请先放大到' + (this.data.station ? '配送城市' : '收货街区')
    if (this.data.enabled !== enabled || this.data.hint !== hint) this.setData({ enabled, hint })
  },
  moved(e) {
    if (!this.map || this.closed || e.type === 'begin' || e.detail && e.detail.type === 'begin') return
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
    if (!pin || this.data.busy) return
    const name = e.detail.name || ''
    this.selection = name ? { ...pin, name } : null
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
    this.setData({ ...(this.base || country), regionName: '' })
    this.describe(this.data.scale)
    this.refreshScale()
  },
  save() {
    if (!this.map || this.data.busy) return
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
        const poi = this.selection
        const label = poi && Math.abs(pin.latitude - poi.latitude) < 0.00025 && Math.abs(pin.longitude - poi.longitude) < 0.00025 ? poi.name : ''
        this.channel.emit('chosen', { point: pin, label })
        ui.back()
      }, fail: error })
    }, fail: error })
  }
})
