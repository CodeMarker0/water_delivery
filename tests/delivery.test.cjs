const test = require('node:test')
const assert = require('node:assert/strict')
const { parseAddress } = require('../miniprogram/lib/parse-address')
const { normalized, validationError } = require('../miniprogram/lib/address')
const destination = require('../miniprogram/lib/destination')
const { renderOrder } = require('../miniprogram/lib/work')
const remote = require('../miniprogram/lib/remote')
const store = require('../miniprogram/lib/store')

const pin = { latitude: 31.23039, longitude: 121.4737 }
const address = { name: '李明', phone: '13800000000', area: '云栖花园', room: '2幢101室', tag: '家', location: pin }
const dataset = data => ({ currentTarget: { dataset: data } })
function page(name) {
  let p
  global.Page = options => {
    p = { ...options, data: structuredClone(options.data), setData(data) { Object.assign(this.data, data) } }
  }
  const file = require.resolve('../miniprogram/pages/' + name + '/index')
  delete require.cache[file]
  require(file)
  delete global.Page
  return p
}
const mockWx = () => ({
  getWindowInfo: () => ({ windowWidth: 390, statusBarHeight: 47 }),
  getStorageSync: () => undefined, setStorageSync() {}, showToast() {}, createMapContext() {}
})

test('local address parser supports loose, labelled, bracketed and full-width contacts in multiple orders', () => {
  const samples = [
    ['李明 13800000000 云栖花园2幢101室', '李明', '云栖花园', '2幢101室'],
    ['138-0000-0000，李女士，长安路88号2栋906', '李女士', '长安路88号', '2栋906'],
    ['四川省 成都市 青羊区 清溪路88号 星河小区3栋502室 李先生 +86 138 0000 0000', '李先生', '四川省成都市青羊区清溪路88号星河小区', '3栋502室'],
    ['收件人：小林\n手机号码：13800000000\n所在地区：上海市 上海市 黄浦区\n详细地址：人民大道100号云栖花园2幢101室', '小林', '上海市黄浦区人民大道100号云栖花园', '2幢101室'],
    ['【收件人】张三【手机】＋８６ １３８００００００００【地址】北京市海淀区中关村大街1号1单元301', '张三', '北京市海淀区中关村大街1号', '1单元301'],
    ['收货人王五联系电话13800000000收货地址广东省深圳市南山区新城一号楼二单元602室', '王五', '广东省深圳市南山区新城', '一号楼二单元602室'],
    ['0086 13800000000王五广东省深圳市福田区梅林路32号春天花园二期5号楼802室', '王五', '广东省深圳市福田区梅林路32号春天花园二期', '5号楼802室'],
    ['北京市朝阳区东三环中路39号建外SOHO A座 1601 13800000000 赵女士', '赵女士', '北京市朝阳区东三环中路39号建外SOHO', 'A座1601'],
    ['浙江省杭州市清水园三栋301张三13800000000', '张三', '浙江省杭州市清水园', '三栋301'],
    ['李明，13800000000，翠竹园，1-3-1208', '李明', '翠竹园', '1-3-1208'],
    ['姓名：赵云，手机号：13800000000，地址：天河公园，门牌号：西门，备注：不要敲门', '赵云', '天河公园', '西门'],
    ['李明 13800000000 江苏省南京市玄武区青山路18号303', '李明', '江苏省南京市玄武区青山路18号', '303']
  ]
  for (const [source, name, area, room] of samples) {
    const { fields, error } = parseAddress(source)
    assert.equal(error, undefined, source)
    assert.deepEqual(fields, { name, phone: address.phone, area, room }, source)
    assert.equal(validationError(normalized(fields)), '')
  }
})

test('ambiguous and masked contacts require a correction; incomplete addresses stay editable', () => {
  assert.match(parseAddress('李明 13800000000 李华 13900000000').error, /多个/)
  assert.match(parseAddress('李明 138****1234 云栖花园').error, /隐藏/)
  assert.match(parseAddress('收货人：张三 电话：1381234567 地址：天河公园').error, /核对/)
  assert.match(parseAddress('姓名：陈女士 姓名：赵女士 电话：13800000000').error, /不唯一/)
  for (const input of ['', '......', '长'.repeat(601)]) assert.ok(parseAddress(input).error)
  assert.deepEqual(parseAddress('13800000000').fields, { phone: address.phone })
  assert.deepEqual(parseAddress('收件人 李强 13800000000 东湖花园').fields,
    { name: '李强', phone: address.phone, area: '东湖花园' })
  assert.equal(parseAddress('上海 黄浦 云栖花园 3幢 1205 13800000000').fields.name, undefined)
})

test('clipboard access requires a tap; manual input wins over a late clipboard result and paste can be undone', t => {
  const requests = []
  global.wx = { ...mockWx(), getClipboardData: o => requests.push(o) }
  t.mock.method(store, 'read', () => ({ addresses: [{ ...address, id: 'A' }] }))
  const p = page('edit-address')
  p.onLoad({ id: 'A' })
  assert.equal(requests.length, 0)
  p.readPaste()
  const source = '李先生 13900000000 新城小区2栋501'
  p.field({ ...dataset({ field: 'name' }), detail: { value: '小李' } })
  requests[0].success({ data: source })
  requests[0].complete()
  assert.equal(p.data.form.name, '小李')
  p.pasteInput({ detail: { value: source } })
  assert.deepEqual(p.data.form, { id: 'A', tag: '家', name: '李先生', phone: '13900000000', area: '新城小区', room: '2栋501' })
  assert.equal(p.data.paste, '')
  assert.ok(p.data.canUndo)
  p.undo()
  assert.deepEqual(p.data.form, { id: 'A', ...address, name: '小李' })
  p.identify('李明 13800000000 新城小区')
  assert.equal(p.data.form.room, '')
  assert.match(p.data.pasteStatus, /请补充/)
  p.undo()
  p.identify('138****1234')
  assert.equal(p.data.form.name, '小李')
  assert.deepEqual(p.data.form.location, pin)
  p.field({ ...dataset({ field: 'area' }), detail: { value: '新城小区' } })
  assert.equal(p.data.form.location, undefined)
})

test('pin picker keeps coordinates out of URLs and allows entering the address after pinning', t => {
  let options, initial
  global.wx = { ...mockWx(), navigateTo(o) { options = o } }
  t.mock.method(store, 'read', () => ({ addresses: [] }))
  t.mock.method(remote, 'mapCenter', () => pin)
  const p = page('edit-address')
  p.onLoad({})
  p.pin()
  assert.equal(options.url, '/pages/pin/index')
  options.success({ eventChannel: { emit(event, info) { initial = info } } })
  assert.deepEqual(initial.center, pin)
  options.events.chosen({ point: pin })
  for (const value of ['云', '云栖', '云栖花园']) {
    p.field({ ...dataset({ field: 'area' }), detail: { value } })
  }
  assert.deepEqual(p.data.form.location, pin)
  assert.equal(normalized(p.data.form).location.latitude, pin.latitude)
  p.clearPin()
  assert.equal(p.data.form.location, undefined)
})

test('picker starts in search without an address, respects station and saved pins and checks real zoom', () => {
  const p = page('pin')
  global.wx = mockWx()
  p.start({})
  assert.equal(p.data.enabled, false)
  assert.equal(p.data.scale, 3)
  assert.equal(p.data.finding, true)
  p.start({ station: true, point: pin })
  assert.equal(p.data.scale, 13)
  assert.ok(p.data.enabled)
  p.start({ center: pin })
  assert.equal(p.data.longitude, pin.longitude)
  assert.equal(p.data.finding, false)
  assert.equal(p.data.enabled, false)
  p.start({ center: pin, point: { latitude: 30, longitude: 120 } })
  assert.equal(p.data.latitude, 30)
  assert.equal(p.data.enabled, true)
  let emitted = 0
  p.map = { getScale: opts => opts.success({ scale: 6 }), getCenterLocation() { assert.fail('national view is too imprecise') } }
  p.channel = { emit: () => emitted++ }
  p.save()
  assert.equal(p.data.busy, false)
  assert.equal(emitted, 0)
  for (const point of [null, {}, { ...pin, latitude: 91 }, { ...pin, longitude: '12' }, { latitude: 0, longitude: 0 }]) {
    assert.equal(destination.point(point), null)
  }
})

test('automatic acceptance allows a blind claim; only a verified active destination can be used', async t => {
  const employee = { role: 'courier', code: 'WORKER' }
  const shared = { id: 'O1', state: 'accepted', total: 1800, lines: [], address: {}, createdAt: Date.now(), extra: { acceptedBy: 'SYSTEM' } }
  const row = renderOrder(shared, employee)
  assert.deepEqual(row.actions.map(a => a.key), ['claim'])
  assert.equal(row.canRoute, false)
  const assigned = { ...shared, address, extra: { ...shared.extra, courier: employee.code } }
  assert.equal(renderOrder(assigned, employee).canRoute, true)
  let current = shared, opened, copied, fallback
  global.wx = { ...mockWx(), openLocation: v => { opened = v }, setClipboardData: v => { copied = v.data }, showModal: v => { fallback = v } }
  const request = t.mock.method(remote, 'fetchData', async path => { assert.equal(path, '/staff/orders/O1'); return current })
  await assert.rejects(destination.route('O1', 'navigate'), /刷新/)
  assert.equal(opened, undefined)
  current = assigned
  await destination.route('O1', 'navigate')
  assert.equal(opened.latitude, pin.latitude)
  assert.equal(opened.scale, 18)
  for (const item of [address.phone, address.name, address.area, address.room]) assert.equal(JSON.stringify(opened).includes(item), false)
  await destination.route('O1', 'copy')
  assert.equal(copied, '云栖花园 2幢101室')
  current = { ...assigned, state: 'done' }
  await assert.rejects(destination.route('O1', 'copy'), /刷新/)
  current = { ...assigned, address: { ...address, location: undefined } }
  await destination.route('O1', 'navigate')
  assert.equal(fallback.confirmText, '复制地址')
  assert.equal(request.mock.calls.length, 5)
})

test('workbench deduplicates incoming orders even when another list is visible', () => {
  const alerts = []
  global.wx = { ...mockWx(), showToast: o => alerts.push(o.title) }
  const p = page('work')
  p.data.filter = 'unpaid'
  const order = { kind: 'new', id: 'O1' }
  p.notice([])
  p.notice([order])
  p.notice([order])
  p.notice([{ ...order, kind: 'assign' }])
  p.notice([{ kind: 'review', id: 'O2' }])
  assert.deepEqual(alerts, ['有新的送水订单', '有新订单指派给你', '有新订单待核实'])
})

test('station map selection is deferred to the returning page and requires confirmation', async t => {
  let modal
  global.wx = { ...mockWx(), showModal: o => { modal = o } }
  t.mock.method(destination, 'pick', (data, choose) => { assert.ok(data.station); choose({ point: pin }) })
  const save = t.mock.method(remote, 'fetchData', async (path, options) => {
    assert.equal(path, '/staff/dispatch-settings')
    assert.equal(options.method, 'PUT')
    assert.deepEqual(options.data, { center: pin, version: 2 })
    return { autoAccept: false, center: pin, version: 3 }
  })
  t.mock.method(remote, 'setCenter', () => {})
  const p = page('dispatch')
  p.apply({ version: 2, autoAccept: false })
  p.select()
  assert.equal(modal, undefined)
  p.onShow()
  assert.match(modal.content, /公开/)
  assert.equal(save.mock.calls.length, 0)
  modal.success({ confirm: true })
  modal.complete()
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(save.mock.calls.length, 1)
  assert.equal(p.data.version, 3)
  assert.equal(p.data.autoAccept, false)
  assert.deepEqual(p.data.center, pin)
  p.toggle({ detail: { value: true } })
  modal.success({ confirm: false })
  modal.complete()
  assert.equal(save.mock.calls.length, 1)
  assert.equal(p.data.autoAccept, false)
})

test('delivery map drops old pins on reassignment and hides data when the page loses access', async t => {
  global.wx = mockWx()
  const stop = { id: '1', area: '江畔小区', room: '一幢', state: 'accepted', slotId: 'soon',
    startsAt: Date.now(), endsAt: Date.now() + 1800000, location: pin }
  const plain = { ...stop, id: '2', room: '二幢', location: undefined }
  const other = { ...stop, id: '3', state: 'delivering', location: { ...pin, longitude: 121.55 } }
  let stops = [stop, plain, other]
  t.mock.method(remote, 'fetchData', async path => {
    assert.equal(path, '/staff/destinations?offset=0')
    if (!stops) throw Error('没有工作台权限')
    return { stops, more: false, limit: 50, owner: false }
  })
  const p = page('route')
  p.onLoad()
  p.visible = true
  t.after(() => p.onUnload())
  await p.refresh()
  assert.equal(p.data.total, 3)
  assert.deepEqual(p.data.markers.map(m => m.id), [1, 3])
  assert.equal(p.data.stops[2].label, '配送中')
  p.marker({ detail: { markerId: 3 } })
  assert.equal(p.data.anchor, 'stop3')
  assert.equal(p.data.selected, '3')
  p.choose(dataset({ number: 1 }))
  assert.equal(p.data.longitude, pin.longitude)
  p.overview()
  assert.equal(p.data.points.length, 2)
  stops = [plain]
  await p.refresh()
  assert.equal(p.data.total, 1)
  assert.equal(p.data.markers.length, 0)
  assert.equal(p.data.count, 0)
  assert.equal(p.data.points.length, 0)
  assert.equal(p.data.latitude, 0)
  stops = null
  await p.refresh()
  assert.equal(p.data.error, '没有工作台权限')
  assert.equal(p.data.stops.length, 0)
  p.onHide()
  assert.equal(p.data.ready, false)
})

test('a delayed address lookup cannot open a navigation app or call after leaving the page', async t => {
  let current = false, contacted
  global.wx = { ...mockWx(), makePhoneCall: o => { contacted = o.phoneNumber }, openLocation: () => assert.fail('page hidden') }
  t.mock.method(remote, 'fetchData', async () => ({ id: '1', state: 'delivering', address }))
  await destination.route('1', 'navigate', () => current)
  await destination.route('1', 'call', () => current)
  assert.equal(contacted, undefined)
  current = true
  await destination.route('1', 'call', () => current)
  assert.equal(contacted, address.phone)
})

test('offline district matching uses explicit geography, disambiguates similar names and never resolves a street as a city', () => {
  const places = require('../miniprogram/lib/places')
  for (const [text, code] of [
    ['上海市黄浦区人民大道100号', '310101'],
    ['广东省 深圳市 南山区 科技园', '440305'],
    ['山东省青岛市市南区', '370202'],
    ['北京海淀区中关村', '110108'],
    ['浙江杭州西湖区', '330106'],
    ['北京市朝阳区', '110105'],
    ['吉林省长春市朝阳区', '220104'],
    ['泉州市丰泽区', '350503'],
    ['东莞市松山湖', '441900'],
    ['武汉市', '420100']
  ]) assert.equal(places.infer(text)?.code, code, text)
  for (const query of ['朝阳区','鼓楼区','南山区幸福花园','上海路1号', '清水小区2号楼', '', '广东省']) assert.equal(places.infer(query), null, query)
  assert.equal(places.infer('朝阳区', { latitude: 39.9, longitude: 116.45 }).code, '110105')
  assert.equal(places.infer('朝阳区', pin), null)
  assert.equal(places.search('南山区')[0].name, '南山区')
  assert.ok(places.search('朝阳区').some(v => v.label.includes('长春市')))
  assert.equal(places.search('广州天河')[0].name, '天河区')
})

test('native location is opt-in; an estimated position alone cannot become the saved destination', () => {
  const cfg = require('../miniprogram/app.json')
  assert.deepEqual(cfg.requiredPrivateInfos, ['chooseLocation', 'getFuzzyLocation'])
  let native, fuzzy, calls = 0
  const alerts = []
  global.wx = { ...mockWx(), chooseLocation: data => { native = data }, getFuzzyLocation: data => { fuzzy = data },
    showToast: o => alerts.push(o.title) }
  const p = page('pin')
  p.start({ label: '上海市黄浦区云栖花园' })
  assert.equal(p.data.finding, false)
  assert.ok(p.data.baseLabel.includes('黄浦区'))
  assert.equal(native, undefined)
  assert.equal(fuzzy, undefined)
  p.locate()
  assert.equal(fuzzy.type, 'gcj02')
  assert.equal(native, undefined)
  fuzzy.success({ ...pin, accuracy: 1000 })
  assert.equal(p.data.enabled, false)
  p.channel = { emit() { calls++ } }
  p.map = { getScale: o => o.success({scale: 17}), getCenterLocation: o => o.success(pin) }
  p.save()
  assert.equal(calls, 0)
  assert.match(alerts[0], /拖动地图/)
  p.choose()
  assert.equal(native.latitude, pin.latitude)
  native.success({ name: '公园东门', latitude: 31.221, longitude: 121.477 })
  assert.equal(p.data.regionName, '公园东门')
  assert.equal(p.data.scale, 17)
  assert.equal(p.data.enabled, true)
  assert.equal(calls, 0)
  p.onUnload()
})

test('declining location is recoverable and grants no implicit permission on the next view', () => {
  let requested=0
  global.wx = { ...mockWx(), getFuzzyLocation: o => { requested++; o.fail({ errMsg: 'getFuzzyLocation:fail auth deny' }) },
    getSetting: o => o.success({ authSetting: { 'scope.userFuzzyLocation': false } }),
    openSetting() { assert.fail('must not open settings without a tap') } }
  const p = page('pin')
  p.start({})
  p.locate()
  assert.equal(p.data.denied, true)
  assert.equal(p.data.locating, false)
  p.search({ detail: { value: '朝阳区' } })
  assert.equal(p.data.count, 2)
  p.selectPlace(dataset({ code: '220104' }))
  assert.equal(p.data.finding, false)
  assert.ok(p.data.baseLabel.includes('长春'))
  assert.equal(requested, 1)
  p.onUnload()
})

test('staff picker revalidates an unmarked order and saves only its point and revision', async t => {
  let payload, options, opened, navigatedBack = false
  global.wx = { ...mockWx(), navigateTo: o => {options = o}, openLocation: o => { opened = o },
    navigateBack: () => { navigatedBack = true } }
  global.getCurrentPages = () => [{}, {}]
  t.after(() => delete global.getCurrentPages)
  const order = { id: 'O1', state: 'accepted', updatedAt: 123, address: { ...address, location: null, area: '上海市黄浦区云栖花园' } }
  t.mock.method(remote, 'fetchData', async (path, params) => {
    if (!params) { assert.equal(path, '/staff/orders/O1'); return order }
    assert.equal(path, '/staff/orders/O1/destination')
    payload = params
  })
  await destination.route('O1', 'pin')
  assert.equal(options.url, '/pages/pin/index')
  let start
  options.success({ eventChannel: { emit: (_, data) => { start = data } } })
  assert.deepEqual(start.job, { id: 'O1', version: 123 })
  assert.equal(JSON.stringify(start).includes(address.phone), false)
  const p = page('pin')
  p.start(start)
  assert.equal(p.data.staff, true)
  await p.saveJob(pin)
  assert.deepEqual(payload, { method: 'PUT', data: { version: 123, location: pin } })
  assert.equal(navigatedBack, true)
  order.deliveryLocation = pin
  await destination.route('O1', 'navigate')
  assert.equal(opened.latitude,pin.latitude)
  order.address.location = { ...pin, latitude: 30 }
  await assert.rejects(destination.route('O1','pin'), /顾客已标点/)
  await destination.route('O1', 'navigate')
  assert.equal(opened.latitude, 30)
})

test('estimated stops are labelled on the map and cannot navigate until confirmed', async t => {
  global.wx = mockWx()
  const stop = { id: 'O1', state: 'accepted', area: '上海市黄浦区云栖花园', room: '1幢', startsAt: Date.now(), endsAt: Date.now(), slotId: 'soon' }
  t.mock.method(remote, 'fetchData', async () => ({ stops: [stop], owner: false, limit: 50 }))
  const p = page('route')
  p.onLoad()
  p.visible = true
  t.after(() => p.onUnload())
  await p.refresh()
  assert.equal(p.data.estimates, 1)
  assert.equal(p.data.confirmed, 0)
  assert.equal(p.data.stops[0].navigable, false)
  assert.match(p.data.markers[0].callout.content, /约黄浦区/)
  stop.deliveryLocation = pin
  await p.refresh()
  assert.equal(p.data.estimates, 0)
  assert.equal(p.data.confirmed, 1)
  assert.equal(p.data.stops[0].navigable, true)
  assert.equal(p.data.stops[0].customerPin, false)
})
