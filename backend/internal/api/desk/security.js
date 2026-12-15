'use strict'

// The public pairing code is deliberately separate from the browser proof.
// No browser secret, session, or order content goes into a URL or web storage.
let loginFlow, confirmFlow, signedCode = '', lastActive = Date.now(), hardExpiry = 0, localMode = false
const pairWait = ms => new Promise(resolve => setTimeout(resolve, ms))
const cleanPair = (prefix) => {
  const img = $('#' + prefix + '-image')
  if (img.src.startsWith('blob:')) URL.revokeObjectURL(img.src)
  img.removeAttribute('src')
  img.hidden = true
  $('#' + prefix + '-code').textContent = ''
}
async function pairCall(path, body) {
  const res = await fetch('/api/v1/desk/' + path, {
    method: body ? 'POST' : 'GET', cache: 'no-store', redirect: 'error',
    headers: body ? { 'Content-Type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined, signal: AbortSignal.timeout(12000)
  })
  if (res.status === 204) return null
  const data = await res.json()
  if (!res.ok) throw Error(data.message || '确认码无法使用，请重新获取')
  return data
}

function stopPair(flow) {
  if (!flow || flow.stopped) return
  flow.stopped = true
  if (flow.proof) pairCall('poll', { ...flow.proof, cancel: true }).catch(() => {})
}

async function waitForApproval(flow, challenge, prefix) {
  const deadline = Date.now() + challenge.expiresIn * 1000
  const img = $('#' + prefix + '-image')
  const label = $('#' + prefix + '-state')
  const bytes = Uint8Array.from(atob(challenge.image), ch => ch.charCodeAt(0))
  img.src = URL.createObjectURL(new Blob([bytes], { type: 'image/png' }))
  img.hidden = false
  $('#' + prefix + '-code').textContent = challenge.pair.match(/.{4}/g).join(' ')
  flow.proof = { pair: challenge.pair, secret: challenge.secret }
  let failures = 0
  while (!flow.stopped && Date.now() < deadline) {
    label.textContent = '等待微信确认 · ' + Math.ceil((deadline - Date.now()) / 1000) + ' 秒有效'
    await pairWait(2100)
    if (flow.stopped) break
    let result
    try {
      result = await pairCall('poll', flow.proof)
      failures = 0
    } catch (err) {
      if (err instanceof TypeError && ++failures < 3) continue
      throw err
    }
    if (flow.stopped) break
    if (result.state === 'denied') throw Error('已在微信中拒绝')
    if (result.state === 'approved') {
      flow.proof = null
      return result
    }
  }
  throw Error(flow.stopped ? '已取消本次操作' : '确认码已过期')
}

async function showSignIn() {
  stopPair(loginFlow)
  const flow = loginFlow = {}
  cleanPair('pair')
  $('#pair-placeholder').hidden = false
  $('#pair-placeholder').textContent = '正在获取登录码…'
  $('#pair-state').textContent = ''
  $('#renew').hidden = true
  $('#login').hidden = true
  $('#pair-box').hidden = false
  try {
    const { mode } = await pairCall('mode')
    if (flow.stopped) return
    localMode = mode === 'dev'
    if (localMode) {
      $('#pair-box').hidden = true
      $('#login').hidden = false
      $('#sign-caption').textContent = '本机联调'
      $('#credential').focus()
      return
    }
    if (mode !== 'wechat') throw Error('当前水站暂未开放微信登录')
    const challenge = await pairCall('start', {})
    if (flow.stopped) return
    $('#pair-placeholder').hidden = true
    const result = await waitForApproval(flow, challenge, 'pair')
    if (flow.stopped || !result.token) return
    cleanPair('pair')
    token = result.token
    signedCode = result.code
    lastActive = Date.now()
    hardExpiry = lastActive + 4 * 60 * 60 * 1000
    $('#signed-name').textContent = result.name || '老板'
    $('#signed-type').textContent = '微信登录 · ' + signedCode.slice(-4)
    $('#pair-state').textContent = '已确认，正在打开后台…'
    navigate('overview')
  } catch (err) {
    if (flow.stopped) return
    stopPair(flow)
    cleanPair('pair')
    $('#pair-placeholder').textContent = '请重新获取登录码'
    $('#pair-placeholder').hidden = false
    $('#pair-state').textContent = errorMessage(err)
    $('#renew').hidden = false
  }
}

async function confirmInWeChat(challenge) {
  if (confirmFlow) throw Error('请完成当前确认')
  const flow = confirmFlow = {}
  const modal = $('#approval')
  $('#approval-summary').textContent = challenge.summary
  modal.showModal()
  try {
    const result = await waitForApproval(flow, challenge, 'approval')
    if (!result.proof || flow.stopped) throw Error('本次操作已取消')
    return result.proof
  } finally {
    stopPair(flow)
    confirmFlow = null
    cleanPair('approval')
    if (modal.open) modal.close()
  }
}

function cancelApproval() {
  stopPair(confirmFlow)
  if ($('#approval').open) $('#approval').close()
}
$('#approval').oncancel = cancelApproval
$('#dismiss-approval').onclick = cancelApproval
$('#renew').onclick = showSignIn

function idleCheck() {
  if (!token || localMode) return
  if (Date.now() - lastActive >= 20 * 60000 || Date.now() >= hardExpiry) {
    endSession()
    flash('会话已过期，请重新登录')
  }
}
function endSession() {
  const auth = token
  logout()
  if (auth && !localMode) {
    fetch('/api/v1/merchant/session', { method:'DELETE', cache:'no-store', redirect:'error',
      headers:{ Authorization:'Bearer ' + auth }, keepalive:true })
      .then(r=>{ if (!r.ok && r.status!==401) throw Error() })
      .catch(()=>flash('本页已退出，网络异常。请在小程序退出所有设备。'))
  }
}

for (const kind of ['pointerdown','keydown','wheel']) {
  document.addEventListener(kind, e => {
    if (!e.isTrusted || !token) return
    idleCheck()
    if (token) lastActive = Date.now()
  }, { capture:true, passive:true })
}
document.addEventListener('visibilitychange', idleCheck)
window.addEventListener('pageshow', e => { if (e.persisted) { idleCheck(); if (token) refresh() } })
setInterval(idleCheck, 5000)
showSignIn()

function readFiltered(path, values, field) {
  const params = { ...values, offset, limit: pageSize+1 }
  const query = (params[field] || '').trim()
  delete params[field]
  const url = path + (query ? '/search' : '') + '?' + new URLSearchParams(params)
  return query ? request(url, 'POST', {query}) : request(url)
}

const auditLabels = { web_login:'网页登录',web_logout:'网页退出',pair_allowed:'允许网页登录',pair_denied:'拒绝网页请求',action_allowed:'确认网页操作',
  identity_denied:'身份核验未通过',approval_denied:'操作确认未通过',...kinds }
function renderAudit(data) {
  $('#audit').innerHTML=table(['时间','事项','渠道','经办会员','操作对象'],data.events.slice(0,pageSize).map(e=>[
    fullDate(e.createdAt),esc(auditLabels[e.event]||'安全操作'),esc(({mini:'小程序',web:'网页',system:'系统'})[e.channel]||'水站'),esc(e.actor||'—'),esc(e.target||'—')
  ]),'还没有安全记录')
  pager('security',data.events.length)
}

function staffControl(m,action) {
  const labels = { suspend:'紧急停用工作台', resume:'恢复工作台权限', revoke:'退出所有设备' }
  const tip = action==='suspend'?'停用后请及时改派在途订单。':action==='revoke'?'如需持续停权，请使用紧急停用。':'原有工作台权限将恢复。'
  if (!labels[action] || !confirm(labels[action]+' · '+m.code+'？'+tip)) return false
  return request('/members/'+encodeURIComponent(m.code),'PUT',{action,expectedRole:m.role,confirmCode:m.code})
}

async function changeRole(m,next) {
  const role = m?.role || 'customer'
  const code = next.code
  if (code === signedCode) throw Error('不能通过网页调整自己的身份')
  if (role==='owner' || next.role==='owner') {
    const input=prompt('此操作涉及老板权限。请核对本人身份并输入完整会员编号。')
    if (!input) return false
    if (input.trim().toUpperCase()!==code) throw Error('会员编号不匹配')
  }
  return request('/members/'+encodeURIComponent(code),'PUT',{action:'role',expectedRole:role,role:next.role,name:next.name,confirmCode:code})
}
