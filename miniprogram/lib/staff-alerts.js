const api = require('./api')
const ui = require('./ui')

const titles = { review: '有新订单待核实', assign: '有新订单指派给你', new: '有新的送水订单' }
let cycle, timer, display, previous, inbox, host
const key = item => item.kind + '-' + item.id

function receive(signals) {
  const rows = signals.filter(s => s.id && ['new', 'review', 'assign'].includes(s.kind))
  const now = new Set(rows.map(key))
  const fresh = previous && rows.filter(item => !previous.has(key(item)))
  previous = now
  if (!fresh || !fresh.length) return
  const kind = fresh[0].kind
  if (wx.vibrateShort) wx.vibrateShort({ type: 'light' })
  const title = fresh.length === 1 ? titles[kind] : fresh.length + ' 笔新任务待处理'
  if (display) display({ title, kind })
  else ui.toast(title)
}

function assignedHere(id) {
  if (previous) previous.add('assign-' + id)
}
function preview() {
  if (display) display({ kind: 'preview', title: '有新的送水订单' })
}
function listen(fn) {
  display = fn
  return () => { if (display === fn) display = null }
}

function stop() {
  cycle = null
  clearTimeout(timer)
}
function schedule(id) {
  if (cycle !== id || inbox || !api.staff()) return
  clearTimeout(timer)
  timer = setTimeout(() => poll(id), 10000)
}
async function poll(id) {
  if (cycle !== id || inbox || !api.staff() || api.origin() !== host) return
  try {
    const result = await api.request('/staff/signals')
    if (cycle === id && !inbox && api.staff() && api.origin() === host) receive(result.signals || [])
  } catch (e) {
    if (cycle === id && (e.status === 403 || !api.staff())) { previous = null; stop() }
  } finally { schedule(id) }
}
function start(visit) {
  stop()
  const id = cycle = {}
  visit.then(() => {
    if (cycle !== id) return
    if (host !== api.origin() || !api.staff()) previous = null
    host = api.origin()
    if (api.staff()) poll(id)
  })
}
// The workbench already retrieves signals alongside the orders.
function work(visible) {
  inbox = visible
  clearTimeout(timer)
  if (!visible && cycle) schedule(cycle)
}

module.exports = { start, stop, work, receive, listen, assignedHere, preview }
