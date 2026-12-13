'use strict'

const $ = selector => document.querySelector(selector)
const states = {
  pending: '待接单', scheduled: '已预约', accepted: '已接单',
  delivering: '配送中', done: '已完成', cancelled: '已取消'
}
const actions = {
  pending: ['accept', '接单'], scheduled: ['dispatch', '开始配送'],
  accepted: ['dispatch', '开始配送'], delivering: ['complete', '确认送达']
}
const pageSize = 20
let token = ''
let filter = 'active'
let offset = 0
let loading = false
let sequence = 0

function currency(fen) {
  return '¥' + (fen / 100).toFixed(2).replace(/\.00$/, '')
}

function date(ms, timeOnly = false) {
  const d = new Date(ms + 8 * 3600000)
  const hhmm = d.toISOString().slice(11, 16)
  return timeOnly ? hhmm : (d.getUTCMonth() + 1) + '月' + d.getUTCDate() + '日 ' + hhmm
}

function logout() {
  token = ''
  sequence++
  loading = false
  $('#desk').hidden = true
  $('#logout').hidden = true
  $('#gate').hidden = false
  $('#orders').replaceChildren()
  $('#credential').value = ''
  $('#message').textContent = ''
}

async function request(path, method = 'GET') {
  const response = await fetch('/api/v1/merchant/orders' + path, {
    method, headers: { Authorization: 'Bearer ' + token }, cache: 'no-store', redirect: 'error'
  })
  if (response.status === 401) {
    logout()
    throw new Error('管理密钥无效，请重新输入')
  }
  const data = await response.json()
  if (!response.ok) throw new Error(data.message || '操作失败')
  return data
}

function actionButton(order, action, label) {
  const button = document.createElement('button')
  button.textContent = label
  if (action !== 'cancel') button.className = 'primary'
  button.addEventListener('click', async () => {
    if (loading) return
    const early = action === 'dispatch' && order.startsAt > Date.now() + 30 * 60000
    const question = early ? '还未到预约时段，确定提前配送？' : label + '？'
    if ((early || action === 'cancel' || action === 'complete') && !window.confirm(question)) return
    button.disabled = true
    loading = true
    const seq = sequence
    let message = ''
    try {
      await request('/' + encodeURIComponent(order.id) + '/' + action, 'POST')
    } catch (error) {
      message = error.message
    } finally {
      if (seq === sequence) {
        loading = false
        button.disabled = false
        await refresh()
      }
      if (message) $('#message').textContent = message
    }
  })
  return button
}

function card(order) {
  const node = $('#order').content.firstElementChild.cloneNode(true)
  function text(selector, value) {
    const element = node.querySelector(selector)
    element.textContent = value
    element.hidden = false
  }
  const { name, phone, area, room } = order.address
  text('.state', states[order.state])
  text('.time', date(order.createdAt) + ' 下单')
  text('.address', area + ' ' + room)
  text('.customer', name + '　' + phone)
  const slot = order.slotId === 'soon'
    ? date(order.endsAt) + ' 前送达'
    : date(order.startsAt) + '–' + date(order.endsAt, true)
  text('.slot', slot)
  if (order.note) text('.note', '备注　' + order.note)
  for (const line of order.lines) {
    const row = document.createElement('li')
    row.className = 'row'
    const item = document.createElement('span')
    item.textContent = line.name + '　' + line.spec
    const qty = document.createElement('span')
    qty.textContent = '× ' + line.qty + '　' + currency(line.qty * line.price)
    row.append(item, qty)
    node.querySelector('ul').append(row)
  }
  if (order.returns || order.deposit) {
    text('.deposit', '退回空桶 ' + order.returns + ' 个　水桶押金 ' + currency(order.deposit))
  }
  text('.total', currency(order.total))
  text('.number', '订单号 ' + order.id)
  const next = actions[order.state]
  if (next) {
    node.querySelector('.actions').append(actionButton(order, 'cancel', '取消订单'), actionButton(order, ...next))
  }
  return node
}

async function refresh() {
  if (loading || !token) return
  loading = true
  const seq = ++sequence
  $('#message').textContent = ''
  try {
    const result = await request('?state=' + filter + '&limit=' + (pageSize + 1) + '&offset=' + offset)
    if (seq !== sequence) return
    if (!result.orders.length && offset > 0) {
      offset = Math.max(0, offset - pageSize)
      loading = false
      return refresh()
    }
    const cards = result.orders.slice(0, pageSize).map(card)
    if (!cards.length) {
      const empty = document.createElement('p')
      empty.className = 'muted'
      empty.textContent = '暂无相关订单'
      cards.push(empty)
    }
    $('#orders').replaceChildren(...cards)
    $('#pages').hidden = !offset && result.orders.length <= pageSize
    $('#prev').disabled = !offset
    $('#next').disabled = result.orders.length <= pageSize
    $('#page').textContent = '第 ' + (offset / pageSize + 1) + ' 页'
    $('#stamp').textContent = date(Date.now(), true) + ' 更新'
    $('#desk').hidden = false
    $('#logout').hidden = false
    $('#gate').hidden = true
  } catch (error) {
    $('#message').textContent = error instanceof TypeError ? '连接失败，请检查送水服务' : error.message
  } finally {
    if (seq === sequence) loading = false
  }
}

$('form').addEventListener('submit', async event => {
  event.preventDefault()
  if (loading) return
  token = $('#credential').value.trim()
  $('#credential').value = ''
  await refresh()
})
$('#logout').addEventListener('click', logout)
$('#refresh').addEventListener('click', refresh)
for (const option of document.querySelectorAll('.segments button')) {
  option.addEventListener('click', () => {
    if (loading) return
    $('.segments [aria-pressed="true"]').setAttribute('aria-pressed', 'false')
    option.setAttribute('aria-pressed', 'true')
    filter = option.dataset.state
    offset = 0
    refresh()
  })
}
$('#next').addEventListener('click', () => { if (!loading) { offset += pageSize; refresh() } })
$('#prev').addEventListener('click', () => { if (!loading) { offset = Math.max(0, offset - pageSize); refresh() } })
setInterval(() => { if (!document.hidden && !$('#desk').hidden) refresh() }, 10000)
