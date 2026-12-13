const { openHour, closeHour, prepMinutes } = require('./rules')
const pad = n => ('0' + n).slice(-2)
const clock = date => pad(date.getHours()) + ':' + pad(date.getMinutes())
const day = date => (date.getMonth() + 1) + '月' + date.getDate() + '日'
const stamp = ms => day(new Date(ms)) + ' ' + clock(new Date(ms))

// The preparation window also applies to future delivery slots.
const prep = prepMinutes * 60000

function deliveryDays(now = Date.now()) {
  const days = []
  const current = new Date(now)
  for (let d = 0; d <= 2; d++) {
    const start = new Date(now)
    start.setDate(current.getDate() + d)
    start.setHours(openHour, 0, 0, 0)
    const end = new Date(start)
    end.setHours(closeHour)
    const slots = []
    const name = ['今天', '明天', '后天'][d]
    if (now >= start.getTime() && now + prep <= end.getTime()) {
      slots.push({ id: 'soon', label: '尽快送达', hint: '约 ' + prepMinutes + ' 分钟', display: '尽快送达', day: day(start) })
    }
    for (let t = start.getTime(); t < end.getTime(); t += 3600000) {
      if (t < now + prep) continue
      const label = clock(new Date(t)) + '–' + clock(new Date(t + 3600000))
      slots.push({ id: String(t), label, display: name + ' ' + label, day: day(start) })
    }
    if (slots.length) days.push({ name, date: day(start), slots })
  }
  return days
}

function findSlot(days, id) {
  for (const item of days) {
    const slot = item.slots.find(s => s.id === id)
    if (slot) return slot
  }
  return null
}

function deliveryLabel(slot, createdAt) {
  if (slot.id === 'soon') {
    const eta = new Date(createdAt + prep)
    return day(eta) + ' ' + clock(eta) + ' 前送达'
  }
  return slot.day + ' ' + slot.label
}

// The station operates on China Standard Time regardless of the phone's timezone.
function stationTime(ms) {
  const date = new Date(ms + 8 * 3600000)
  return {
    day: (date.getUTCMonth() + 1) + '月' + date.getUTCDate() + '日',
    clock: pad(date.getUTCHours()) + ':' + pad(date.getUTCMinutes()),
    dayIndex: Math.floor(date.getTime() / 86400000)
  }
}

function serverDays({ now, rules, slots }) {
  const groups = []
  const today = stationTime(now)
  for (const slot of slots) {
    const start = stationTime(slot.startsAt)
    const end = stationTime(slot.endsAt)
    const name = ['今天', '明天', '后天'][start.dayIndex - today.dayIndex]
    let group = groups[groups.length - 1]
    if (!group || group.date !== start.day) {
      group = { name, date: start.day, slots: [] }
      groups.push(group)
    }
    const label = start.clock + '–' + end.clock
    group.slots.push(slot.id === 'soon'
      ? { id: 'soon', label: '尽快送达', display: '尽快送达', hint: '约 ' + rules.prepMinutes + ' 分钟' }
      : { id: slot.id, label, day: start.day, display: name + ' ' + label })
  }
  return groups
}

function serverDelivery(order) {
  const start = stationTime(order.startsAt)
  const end = stationTime(order.endsAt)
  if (order.slotId === 'soon') return end.day + ' ' + end.clock + ' 前送达'
  return start.day + ' ' + start.clock + '–' + end.clock
}

module.exports = { pad, day, stamp, clock, deliveryDays, findSlot, deliveryLabel, serverDays, serverDelivery }
