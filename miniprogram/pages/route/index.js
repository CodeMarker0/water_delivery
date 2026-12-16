const ui = require('../../lib/ui')
const remote = require('../../lib/remote')
const destination = require('../../lib/destination')
const places = require('../../lib/places')
const { serverDelivery } = require('../../lib/time')

function markers(stops, selected) {
  const pins = stops.filter(s => s.point).map(s => {
    const active = s.id === selected
    const size = s.estimate ? 1 : active ? 32 : 26
    return {
      latitude: s.point.latitude, longitude: s.point.longitude, id: s.number, width: size, height: size, zIndex: active ? 2 : 1,
      iconPath: '../../assets/icons/location' + (active ? '-blue' : '') + '.png',
      callout: {
        content: s.estimate ? s.number + ' 约' + s.estimate : String(s.number), display: 'ALWAYS', padding: 5, fontSize: 13,
        borderRadius: 8, bgColor: s.estimate ? '#fff1d7' : active ? '#087af6' : '#ffffff',
        color: s.estimate ? '#934f00' : active ? '#ffffff' : '#14161b'
      }
    }
  })
  // Send plain data across the native map bridge, without reactive wrappers.
  return JSON.parse(JSON.stringify(pins))
}

const empty = { total: 0, stops: [], markers: [], points: [], selected: '', count: 0, latitude: 0, longitude: 0 }
Page({
  data: { ...empty, offset: 0, more: false, owner: false, ready: false, error: '', scale: 15, anchor: '' },
  back: ui.back,
  onLoad() { this.setData({ nav: ui.metrics(), hasMap: !!wx.createMapContext }) },
  onShow() { this.visible = true; this.load(this.data.offset) },
  onHide() {
    this.visible = false
    clearTimeout(this.timer)
    this.request = null
    this.setData({ ...empty, ready: false, anchor: '' })
  },
  onUnload() { this.visible = false; this.request = null; clearTimeout(this.timer) },
  refresh() { return this.load(this.data.offset) },
  async load(offset) {
    if (!this.visible) return
    clearTimeout(this.timer)
    const req = this.request = {}
    try {
      const result = await remote.fetchData('/staff/destinations?offset=' + offset)
      if (req !== this.request || !this.visible) return
      if (offset && !result.stops.length) return this.load(0)
      const stops = result.stops.map((s, index) => {
        const exact = destination.point(s.location) || destination.point(s.deliveryLocation)
        const region = !exact && places.infer(s.area, remote.mapCenter())
        return {
          id: s.id, number: offset + index + 1, point: exact || destination.point(region), customerPin: !!s.location,
          estimate: region ? region.name : '', zoom: region ? region.scale : 17, navigable: !!exact,
          address: s.area + ' ' + s.room, slot: serverDelivery(s),
          label: result.owner ? s.courierName || '待指派' : s.state === 'delivering' ? '配送中' : '待出发'
        }
      })
      const pins = stops.filter(s => s.point)
      const keep = stops.find(s => s.id === this.data.selected)
      const target = keep || pins[0] || stops[0]
      const selected = target ? target.id : ''
      const reset = !keep || this.data.count !== pins.length ||
        stops.some((s, i) => {
          const old = this.data.stops[i]
          return !old || old.id !== s.id || old.point?.latitude !== s.point?.latitude || old.point?.longitude !== s.point?.longitude
        })
      const changes = {
        stops, total: stops.length, selected, count: pins.length, estimates: pins.filter(s => s.estimate).length,
        confirmed: pins.filter(s => s.navigable).length,
        ready: true, error: '', owner: result.owner, offset, more: result.more, limit: result.limit
      }
      if (reset) {
        changes.anchor = target ? 'stop' + target.number : ''
        Object.assign(changes, pins[0] ? pins[0].point : { latitude: 0, longitude: 0 })
        changes.points = pins.length > 1 ? pins.map(s => s.point) : []
        changes.scale = pins[0] && pins[0].estimate ? pins[0].zoom : 15
      }
      changes.markers = markers(stops, selected)
      this.setData(changes)
    } catch (err) {
      if (this.visible && req === this.request) this.setData({ ...empty, ready: true, error: err.message, more: false })
    } finally {
      if (this.visible && req === this.request) {
        this.request = null
        if (!this.data.error) this.timer = setTimeout(() => this.refresh(), 15000)
      }
    }
  },
  turn(event) {
    if (this.request) return
    const direction = Number(event.currentTarget.dataset.delta)
    return this.load(Math.max(0, this.data.offset + direction * this.data.limit))
  },
  marker(e) { this.select(Number((e.detail && e.detail.markerId) || e.markerId), true) },
  choose(e) { this.select(Number(e.currentTarget.dataset.number), false) },
  select(number, onMap) {
    const stop = this.data.stops.find(s => s.number === number)
    if (!stop) return
    const changes = { selected: stop.id, markers: markers(this.data.stops, stop.id) }
    if (onMap) changes.anchor = 'stop' + stop.number
    else if (stop.point) Object.assign(changes, stop.point, { scale: stop.zoom, points: [] })
    this.setData(changes)
  },
  overview() {
    const points = this.data.stops.filter(s => s.point).map(s => s.point)
    if (points.length) this.setData({ ...points[0], scale: points.length === 1 ? this.data.stops.find(s => s.point).zoom : 15, points: points.length > 1 ? points : [] })
  },
  async route(e) {
    const { id, action } = e.currentTarget.dataset
    if (!this.visible || this.routing || !this.data.stops.some(s => s.id === id)) return
    this.routing = true
    try {
      await destination.route(id, action, () => this.visible)
    } catch (err) {
      if (!this.visible) return
      ui.toast([403, 404].includes(err.status) ? '订单已改派或已结束' : err.message)
      this.refresh()
    } finally { this.routing = false }
  }
})
