'use strict'

const $ = selector => document.querySelector(selector)
const $$ = selector => [...document.querySelectorAll(selector)]
const tabs = { overview: '营业概览', orders: '配送订单', goods: '商品管理', team: '会员管理', ledger: '经营流水', offers: '储值与优惠', security: '安全记录' }
const states = { review: '待核实', pending: '待接单', scheduled: '已预约', accepted: '已接单', delivering: '配送中', done: '已送达', cancelled: '已取消' }
const roles = { owner: '老板', courier: '送水工', customer: '顾客' }
const kinds = {
  auto_accept:'自动接单', claim:'认领配送', destination:'配送补点', dispatch_settings:'接单设置',
  suspend:'紧急停用', resume:'恢复权限', revoke:'退出所有设备', approve:'核实通过',
  inventory: '库存开关', stock: '调整库存', member: '会员管理',
  place: '下单', accept: '接单', assign: '指派配送', dispatch: '开始配送', complete: '送达', receive: '确认收货', cancel: '取消',
  collect: '到付收款', sale: '订单结清', spend: '余额抵扣', refund: '余额退回', recharge: '微信充值',
  coupon: '发券', redeem: '核销优惠券', restore: '退回优惠券', offer: '调整活动',
  role: '调整权限', product_create: '新增商品', product_edit: '编辑商品', list: '上架', delist: '下架'
}
let dispatchSettings = null
let token = '', view = 'overview', state = 'active', period = 'today', offset = 0
let generation = 0, busy = false, editing, lastPending, notifications = false, timer, filter = {}, couponAttempt
let people = [], products = [], orders = [], csv = []
let members = [], memberQuery = {}, tracking = false, imageStorage = 'files', previewURL
const pageSize = 20
const esc = value => String(value ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c])
const currency = fen => '¥' + (Number(fen || 0) / 100).toFixed(2).replace(/\.00$/, '')
const signed = n => n ? (n > 0 ? '+' : '−') + currency(Math.abs(n)) : '—'
const iso = ms => new Date(ms + 28800000).toISOString()
const date = ms => iso(ms).slice(5, 16).replace('T', ' ')
const fullDate = ms => ms ? iso(ms).slice(0, 16).replace('T', ' ') : '暂无记录'
const clock = ms => iso(ms).slice(11, 16)
const empty = (label, help = '') => '<div class="empty"><strong>' + esc(label) + '</strong><p>' + esc(help) + '</p></div>'
function cents(value) {
  const match = /^(\d{1,7})(?:\.(\d{1,2}))?$/.exec(String(value).trim())
  if (!match) throw Error('金额请填写非负数，最多保留两位小数')
  return Number(match[1]) * 100 + Number(((match[2] || '') + '00').slice(0, 2))
}
function flash(text) {
  clearTimeout(timer)
  $('#message').textContent = text
  $('#message').hidden = false
  timer = setTimeout(() => { $('#message').hidden = true }, 3200)
}
function errorMessage(err) { return err instanceof TypeError ? '连接失败，请检查水站服务' : err.message }
function logout() {
  cancelApproval()
  signedCode=''
  dispatchSettings=null
  $('#auto-accept').disabled=true
  $('#signed-name').textContent = '水站管理员'
  $('#signed-type').textContent = ''
  $('#audit').replaceChildren()
  generation++
  token = ''
  busy = false
  notifications = false
  lastPending = undefined
  people = []; products = []; orders = []; csv = []; filter = {}
  members = []; memberQuery = {}
  couponAttempt = undefined
  if ($('#editor').open) $('#editor').close()
  for (const form of $$('form')) form.reset()
  for (const id of ['cards','waiting','metrics','members','fields','catalog','journal','snapshot','capabilities','error','directory','report-detail']) $('#' + id).replaceChildren()
  $('#desk').hidden = true
  $('#gate').hidden = false
  $('#notify').textContent = '开启浏览器新单提醒'
  document.title = '清屿送水 · 水站管理'
  showSignIn()
}
async function request(path, method = 'GET', data, key, proof) {
  if (!token) throw Error('请登录')
  const auth = token
  const binary = data instanceof ArrayBuffer
  const res = await fetch('/api/v1/merchant' + path, {
    method, cache: 'no-store', redirect: 'error',
    headers: { Authorization: 'Bearer ' + auth, ...(Date.now()-lastActive < 12500 ? {'X-Desk-Active':'1'} : {}), ...(proof ? {'X-Desk-Approval':proof} : {}), ...(data ? { 'Content-Type': binary ? 'application/octet-stream' : 'application/json' } : {}),
      ...(key ? { 'Idempotency-Key': key } : {}) },
    body: binary ? data : (data ? JSON.stringify(data) : undefined)
  })
  if (auth !== token) throw Error('会话已结束')
  if (res.status === 401) { logout(); throw Error('登录已失效，请重新确认') }
  if (res.status === 428 && !proof) {
    const grant=await confirmInWeChat(await res.json())
    if (!token || token!==auth) throw Error('会话已结束')
    return request(path,method,data,key,grant)
  }
  if (res.status === 204) return null
  if (res.status === 413) throw Error('图片过大，请压缩后重新上传')
  const body = await res.json()
  if (auth !== token) throw Error('会话已结束')
  if (!res.ok) throw Error(body.message || '请求未完成，请稍后再试')
  return body
}
function table(headers, rows, placeholder) {
  if (!rows.length) return empty(placeholder)
  const heading = h => Array.isArray(h) ? esc(h[0]) + '<small>' + esc(h[1]) + '</small>' : esc(h)
  return '<table><thead><tr>' + headers.map(h => '<th>' + heading(h) + '</th>').join('') +
    '</tr></thead><tbody>' + rows.map(row => '<tr>' + row.map(escaped => '<td>' + escaped + '</td>').join('') + '</tr>').join('') + '</tbody></table>'
}
function pager(id, count) {
  $('#' + id + '-pages').innerHTML = !offset && count <= pageSize ? '' :
    `<button data-move="-1" class="control" ${offset ? '' : 'disabled'}>上一页</button><span>第 ${offset / pageSize + 1} 页</span><button class="control" data-move="1" ${count > pageSize ? '' : 'disabled'}>下一页</button>`
}
function since() {
  const to = iso(Date.now()).slice(0, 10)
  const from = period === 'week' ? iso(Date.now() - 6 * 86400000).slice(0, 10) : period === 'month' ? to.slice(0, 8) + '01' : to
  return '?from=' + from + '&to=' + to
}
function renderDispatch(settings) {
  dispatchSettings = settings
  $('#auto-accept').disabled = !settings
  $('#auto-accept').setAttribute('aria-checked',String(!!settings?.autoAccept))
  $('#dispatch-info').textContent = settings?.autoAccept
    ? '普通订单自动接单，预约单保留时段。送水工可认领，老板也可指派。'
    : '新订单等待人工接单。切换后不改变已有订单。'
}
$('#auto-accept').onclick = e => {
  if (!dispatchSettings || busy || !token) return
  const next = !dispatchSettings.autoAccept
  if (!confirm((next ? '开启自动接单？' : '改为手动接单？') + '需核实的订单仍由老板确认，当前订单不受影响。')) return
  const change={autoAccept:next,version:dispatchSettings.version}
  run(async()=>{
    const saved=await request('/dispatch-settings','PUT',change)
    renderDispatch(saved)
  },e.currentTarget)
}
function renderSummary(r) {
  $('#reviews').hidden = !r.reviewing
  $('#reviews').textContent = '有 ' + (r.reviewing || 0) + ' 笔订单待核实　查看订单 ›'
  const cells = [['订单结清额', currency(r.sales), r.salesCount + ' 笔 · 含押金 ' + currency(r.deposits)], ['新增订单', r.orders, '包含已取消订单'],
    ['货到收款', currency(r.collected), '按实际收款时间'], ['微信充值', currency(r.topups), '另赠 ' + currency(r.gifts)]]
  $('#metrics').innerHTML = cells.map(([label, number, note]) => `<div class="panel metric"><span>${label}</span><strong>${number}</strong><small>${note}</small></div>`).join('')
  $('#snapshot').innerHTML = [['待配送', r.waiting + ' 笔'], ['待收款', currency(r.outstanding)], ['会员总余额',currency(r.balance)],
    ['本期抵扣',currency(r.spent)], ['本期退回',currency(r.refund)]].map(([k,v])=>`<div><span>${k}</span><b>${v}</b></div>`).join('')
}
function renderReport(r) {
  const rate=r.visitors?Math.round(1000*r.orderingVisitors/r.visitors)/10+'%':'—'
  const stats=[['访问人数',r.visitors+' 人'],['下单访客',r.orderingVisitors+' 人'],['访客下单率',rate],['新增会员',r.newMembers+' 人'],
    ['下单会员',r.customers+' 人'],['已送达',r.delivered+' 单'],['取消订单',r.cancelled+' 单'],['订单均价',r.summary.salesCount?currency(Math.round(r.summary.sales/r.summary.salesCount)):'—']]
  const goods=table(['商品','已结清件数','券前金额'],r.products.map(p=>['<b>'+esc(p.name)+'</b><small>'+esc(p.spec)+'</small>',p.quantity,currency(p.gross)]),'该时段暂无结清商品')
  const riders=table(['实际配送人','送达单数','件数','回收空桶'],r.couriers.map(c=>[esc(c.name||'历史配送'),c.orders,c.units,c.returned]),'该时段暂无配送记录')
  const daily=r.days.length>1?'<details class="daily"><summary>查看每日访问、订单与结清金额</summary><div class="panel scroll">'+
    table(['日期','访问人数','下单笔数','结清额'],r.days.slice().reverse().map(day=>[esc(day.date),day.visitors,day.orders,currency(day.sales)]),'暂无记录')+'</div></details>':''
  $('#report-detail').innerHTML='<div class="subhead"><h2>经营明细</h2></div>'+
    '<div class="line-items">'+stats.map(([k,v])=>'<div><span>'+k+'</span><b>'+v+'</b></div>').join('')+'</div>'+
    '<p class="hint">访客包含水站成员，每人在所选时段只计一次。下单访客指期间访问且有未取消订单的会员。启用统计前的访问不补记。</p>'+
    '<div class="columns"><section><h3>商品销量</h3><div class="panel scroll">'+goods+'</div></section>'+
    '<section><h3>配送表现</h3><div class="panel scroll">'+riders+'</div></section></div>'+daily+
    '<p class="hint">下单与取消按下单日统计，配送按送达日，结清按结清日。商品金额不含押金，展示前 20 款。</p>'
}
function imageURL(key) {
  if(!/^[0-9a-f]{64}$/.test(key||''))return ''
  const path=imageStorage==='s3'?'object-images':(imageStorage==='database'?'catalog-images':'product-images')
  return '/api/v1/'+path+'/'+key+'.jpg'
}
function publicPhoto(p) {
  if (!['s3','s3-files'].includes(imageStorage) || !imageURL(p.imageKey) || !p.imageUrl) return ''
  try {
    const url=new URL(p.imageUrl)
    return url.protocol==='https:' && !url.search && !url.hash && !url.username && !url.password &&
      url.pathname.endsWith('/'+p.imageKey+'.jpg') ? url.href : ''
  } catch { return '' }
}
async function uploadPhoto(file) {
  if(file.size>5*1024*1024)throw Error('图片不能超过 5 MB')
  const bytes=await file.arrayBuffer()
  const size=20*1024
  const count=imageStorage==='database'?Math.ceil(bytes.byteLength/size):1
  const url='/product-images'
  let result
  if(count===1)result=await request(url,'POST',bytes)
  else{
    const id=crypto.randomUUID().replaceAll('-','')
    const endpoint=url+'?upload='+id+'&count='+count+'&part='
    for(let i=0;i<count-1;i+=4) {
      $('#save').textContent='上传 '+Math.round(i*100/count)+'%'
      await Promise.all(Array.from({length:Math.min(4,count-1-i)},(_,j)=>
        request(endpoint+(i+j),'POST',bytes.slice((i+j)*size,(i+j+1)*size))))
    }
    result=await request(endpoint+(count-1),'POST',bytes.slice((count-1)*size))
  }
  if(!imageURL(result.imageKey))throw Error('未能确认图片保存结果')
  return result.imageKey
}
function stockForm(p) {
  const path='/inventory/'+encodeURIComponent(p.id)
  const tracked=Number.isInteger(p.stock)
  dialog('调整库存','<p>'+esc(p.name)+' · '+esc(p.spec)+'　当前 '+(tracked?p.stock+' '+esc(p.unit):'不限量')+'</p>'+
    select('操作','mode',tracked?{count:'盘点',add:'补货',unlimited:'不限量'}:{count:'设置实际库存',unlimited:'不限量'},'count')+
    field('实际库存','quantity',tracked?p.stock:'','number','min="0" max="99999999" step="1" required')+
    '<div id="history" class="scroll"></div>',async data=>{
      const input={version:p.stockVersion||0,tracked:data.mode!=='unlimited'}
      if(input.tracked)input.quantity=Number(data.quantity)+(data.mode==='add'?p.stock:0)
      if(input.quantity>99999999)throw Error('库存不能超过 99999999')
      await request(path,'PUT',input)
    },'保存库存')
  const form=$('#edit').elements
  form.mode.onchange=()=>{
    form.quantity.disabled=form.mode.value==='unlimited'
    form.quantity.value=form.mode.value==='count' && tracked?p.stock:''
    form.quantity.min=form.mode.value==='add'?'1':'0'
    form.quantity.parentNode.firstChild.textContent=form.mode.value==='add'?'补货数量':'实际库存'
  }
  const box=$('#history')
  request(path+'/history?limit=10').then(data=>{
    box.innerHTML=table(['时间','变动','结余'],data.movements.map(row=>[date(row.createdAt),
      ({count:'盘点',order:'订单',cancel:'取消'})[row.kind]+' '+(row.delta>0?'+':'')+row.delta,row.tracked?row.afterQty:'不限量']),'暂无库存变动')
  }).catch(err=>{box.textContent=errorMessage(err)})
}
function renderDirectory(data) {
  members=data.members.slice(0,pageSize)
  $('#directory-title').textContent='会员名册 · '+data.total+' 人'
  $('#directory').innerHTML=table(['会员','身份',['最近访问','注册时间'],'订单','累计消费','余额','可用券','操作'],members.map((m,i)=>{
    const button=(key,label)=>'<button class="link" data-customer="'+i+'" data-option="'+key+'">'+label+'</button>'
    const operations=[button('note','备注'),button('coupon','发券'),button('ledger','流水')]
    if (m.role!=='customer') {
      if (m.code !== signedCode) operations.push(button(m.suspended?'resume':'suspend',m.suspended?'恢复权限':'紧急停用'))
      operations.push(button('revoke','退出设备'))
    }
    if(m.role==='customer')operations.push(button('grant','授权'),button('limit',m.blocked?'恢复下单':'限制下单'))
    return ['<b>'+esc(m.name||m.contactName||m.remark||'会员 '+m.code.slice(-4))+'</b><small>'+esc(m.code)+(m.masked?'　'+esc(m.masked):'')+'</small>'+
      (m.remark && (m.name||m.contactName)?'<small>'+esc(m.remark)+'</small>':''),
      roles[m.role]+(m.suspended?'<small>工作台已停用</small>':'')+(m.blocked?'<small>限制下单</small>':''),fullDate(m.lastVisit)+'<small>'+fullDate(m.joined)+'</small>',
      m.orderCount,currency(m.settled),currency(m.balance),m.couponCount,operations.join('　')]
  }),'未找到相关会员')
  pager('team',data.members.length)
}
function memberAction(btn,m) {
  if(!m)return
  const action=btn.dataset.option
  if (['suspend','resume','revoke'].includes(action)) return run(()=>staffControl(m,action),btn)
  if(action==='grant')return memberForm({...m,name:m.contactName})
  if(action==='coupon'){
    navigate('offers')
    $('#coupon').elements.code.value=m.code
    $('#coupon').scrollIntoView({block:'center'})
    return
  }
  if(action==='ledger'){
    filter={ref:m.code,category:'all'}
    $('#filter').reset()
    $('#filter').elements.ref.value=m.code
    return navigate('ledger')
  }
  const update=changes=>request('/members/'+encodeURIComponent(m.code),'PUT',{action:'preferences',expectedRole:m.role,...changes})
  if(action==='note')return dialog('会员备注',field('仅老板可见','remark',m.remark,'text','maxlength="80"'),data=>update(data))
  if(action==='limit' && confirm((m.blocked?'恢复':'限制')+'会员 '+m.code+' 下单？历史订单和余额将保留。'))run(()=>update({blocked:!m.blocked}),btn)
}
$('#find-member').onsubmit=e=>{
  e.preventDefault()
  memberQuery=Object.fromEntries(new FormData(e.target))
  offset=0
  refresh()
}
$('#stock-switch').onclick=e=>{
  const msg=tracking?'暂停后新订单不再扣减库存。已记录的数量保留。':'已设置库存的商品将按剩余数量销售。未设置库存的商品仍然不限量。'
  if(confirm(msg+'确认继续？'))run(()=>request('/inventory','PUT',{enabled:!tracking}),e.currentTarget)
}
function orderCard(o) {
  const x = o.extra || { cashDue: o.total }, address = o.address
  const due = !x.legacy && !x.collectedAt && x.cashDue > 0
  const open = ['accepted', 'scheduled'].includes(o.state)
  const slot = o.slotId === 'soon' ? date(o.endsAt) + ' 前送达' : date(o.startsAt) + '–' + clock(o.endsAt)
  const action = (key, name, main = false) => `<button class="${main ? 'primary' : 'control'}" data-order="${esc(o.id)}" data-action="${key}">${name}</button>`
  const buttons = []
  if (!['done','cancelled'].includes(o.state)) buttons.push(action('cancel','取消'))
  if (o.state === 'review') buttons.push(action('approve','核实通过',true))
  if (o.state === 'pending') buttons.push(action('accept','接单',true))
  if (open || o.state === 'delivering') buttons.push(action('assign', x.courier ? '改派' : '指派配送'))
  if (open) buttons.push(action('dispatch',x.courier ? '开始配送' : '老板自送',true))
  if (o.state === 'delivering') buttons.push(action('complete','确认送达',true))
  if (o.state === 'done' && due) buttons.push(action('collect','确认收款',true))
  const items = o.lines.map(l=>`<li><span>${esc(l.name)} <small>${esc(l.spec)}</small></span><span>× ${l.qty}　${currency(l.price*l.qty)}</span></li>`).join('')
  return `<article class="panel order">
    <div class="row"><span class="pill ${esc(o.state)}">${o.state === 'done' && due ? '待收款' : states[o.state]}</span><b>${slot}</b></div>
    <h2>${esc(address.area)} ${esc(address.room)}</h2>
    ${o.reviewReason ? '<div class="review-note">'+esc(o.reviewReason)+' · 请先联系顾客核实</div>' : ''}
    <p>${esc(address.name)}　${esc(address.phone)}</p>
    ${o.note ? '<p class="note">备注　' + esc(o.note) + '</p>' : ''}
    <ul>${items}</ul>
    ${o.returns || o.deposit ? `<p>退回 ${o.returns} 个空桶　押金 ${currency(o.deposit)}</p>` : ''}
    ${x.discount ? '<p>用券抵扣 ' + currency(x.discount) + '</p>' : ''}
    ${x.giftPaid || x.principalPaid ? '<p>余额抵扣 ' + currency(x.giftPaid + x.principalPaid) + '</p>' : ''}
    <div class="assignment"><span>接单 · ${esc(x.acceptedName || '待接单')}</span><span>配送 · ${esc(x.courierName || '待指派')}</span></div>
    <div class="row price"><small>合计 ${currency(o.total)}</small><b>${o.state === 'cancelled' ? '已取消' : x.legacy ? '历史订单 · 无收款记录' : (x.collectedAt ? '已收 ' : '到付 ') + currency(x.cashDue)}</b></div>
    <div class="actions">${buttons.join('')}</div>
    <div class="order-time">${o.ticket ? '单号 ' + esc(o.ticket) + '　' : ''}${date(o.createdAt)} 下单　${esc(o.id)}</div>
  </article>`
}
function renderOrders(result, overview) {
  orders = result.orders.slice(0, overview ? 4 : pageSize)
  const id = overview ? '#waiting' : '#cards'
  $(id).classList.add('cards')
  $(id).innerHTML = orders.length ? orders.map(orderCard).join('') : empty(overview ? '所有新单都已处理' : '暂无相关订单', '接到新订单时，这里会自动更新。')
  if (!overview) pager('orders', result.orders.length)
}
function renderProducts(data) {
  products = data.products
  imageStorage = data.imageStorage
  tracking = data.inventoryEnabled
  $('#stock-switch').textContent = tracking ? '暂停库存管理' : '开启库存管理'
  const active = products.filter(p=>p.active).length
  $('#inventory').textContent = '上架 ' + active + ' 款　下架 ' + (products.length-active) + ' 款　库存管理' + (tracking ? '已开启' : '已暂停')
  $('#catalog').innerHTML = table(['商品','类别','单价','桶型','排序','库存','状态','操作'], products.map((p,i)=>{
    const external = publicPhoto(p)
    const src = external || imageURL(p.imageKey) || (/^[a-f0-9]{32}$/.test(data.assetVersion) && /^[a-z0-9-]+$/.test(p.id) ? '/assets/' + data.assetVersion + '/products/' + p.id + '.jpg' : '')
    const photo = `<div class="photo"><svg><use href="#drop"/></svg>${src ? '<img src="' + esc(src) + '" data-fallback="' + (external ? imageURL(p.imageKey) : '') + '" alt="">' : ''}</div>`
    return [`<div class="product">${photo}<div><b>${esc(p.name)}</b><small>${esc(p.spec)} · ${esc(p.id)}</small></div></div>`,esc(p.category),currency(p.price),p.returnable?'循环桶':'免押金',p.position,
      `<button class="link ${p.stock <= 5?'red':''}" data-stock="${i}">${Number.isInteger(p.stock) ? p.stock+' '+esc(p.unit) : '不限量'} ›</button>`,
      `<span class="pill ${p.active?'done':''}">${!p.active ? '已下架' : (tracking && p.stock===0 ? '售罄' : '在售')}</span>`,
      `<button class="link" data-product="${i}">编辑</button>　<button class="link" data-switch="${i}">${p.active?'下架':'上架'}</button>`]
  }), '还没有商品')
  $$('#catalog img').forEach(img => {
    const retry = () => {
      if (!img.dataset.fallback) return img.remove()
      img.src=img.dataset.fallback
      delete img.dataset.fallback
    }
    img.addEventListener('error', retry)
    if (img.complete && !img.naturalWidth) retry()
  })
}
function renderMembers(data) {
  people = data.team
  $('#members').innerHTML = table(['称呼','会员编号','身份','操作'],people.map((p,i)=>[
    '<b>' + esc(p.name) + '</b>',esc(p.code),roles[p.role],
    `<button class="link" data-member="${i}">调整</button>　<button class="link red" data-remove="${i}">撤销权限</button>`]),'暂未授权任何成员')
}
function renderJournal(data) {
  if (data.recharges) {
    const headers = ['创建时间','充值单号','会员编号','状态','本金','赠金','到账时间','微信交易号']
    const rows = data.recharges.slice(0,pageSize).map(r=>[
      iso(r.createdAt).slice(0,19).replace('T',' '),r.id,r.member,
      ({paid:'已到账',pending:'待确认',closed:'已关闭'})[r.state] || r.state,currency(r.amount),currency(r.bonus),
      r.paidAt ? iso(r.paidAt).slice(0,19).replace('T',' ') : '—',r.transactionId || '—'
    ])
    csv=[headers,...rows]
    $('#csv').disabled=!rows.length
    $('#journal').innerHTML=table(headers,rows.map(row=>row.map(esc)),'此条件下暂无充值单')
    pager('ledger',data.recharges.length)
    return
  }
  const headers = ['时间','事项','金额','现金流入','本金变动','赠金变动','关联单号','会员编号','经手人','说明']
  const rows = data.entries.slice(0,pageSize).map(e=>[
    iso(e.createdAt).slice(0,19).replace('T',' '), kinds[e.kind] || e.kind, e.amount ? currency(e.amount) : '—', signed(e.cash),
    signed(e.principal), signed(e.gift),e.reference || '—',e.member || '—',e.operator || '—',
    e.kind === 'role' ? e.note.replace(/owner|courier|customer/g, k => roles[k]) : (e.note || '—')
  ])
  csv=[headers,...rows]
  $('#csv').disabled=!rows.length
  $('#journal').innerHTML=table(headers,rows.map(row=>row.map(esc)),'此条件下暂无流水')
  pager('ledger',data.entries.length)
}
function exportPage() {
  if (!token || view !== 'ledger' || csv.length <= 1) return
  const field = v => {
    const s = String(v)
    return '"' + (/^\s*[=+@\-\t\r]/.test(s) ? "'" : '') + s.replaceAll('"','""') + '"'
  }
  const blob = new Blob(['\ufeff' + csv.map(row=>row.map(field).join(',')).join('\r\n')], {type:'text/csv;charset=utf-8'})
  const link=document.createElement('a')
  link.href=URL.createObjectURL(blob)
  link.download='清屿送水-流水-'+iso(Date.now()).slice(0,10)+'-第'+(offset/pageSize+1)+'页.csv'
  link.click()
  setTimeout(()=>URL.revokeObjectURL(link.href),1000)
}
function renderOffers(data) {
  $('#capabilities').textContent = '微信充值' + (data.paymentEnabled ? '已配置' : '未开通') + '　·　微信订阅提醒' + (data.notificationsEnabled?'已配置':'未配置')
  for (const [k,v] of Object.entries(data.offer)) if ($('#program').elements[k]) $('#program').elements[k].value = k === 'days' ? v : v/100
}

function updatePending(rows) {
  const ids = rows.map(o=>(o.kind||'new')+'-'+o.id)
  const fresh = lastPending && ids.some(id=>!lastPending.includes(id))
  lastPending=ids
  const count=ids.length===100?'99+':String(ids.length)
  $('#badge').hidden=!ids.length
  $('#badge').textContent=count
  document.title=(ids.length?'('+count+') ':'')+'清屿送水 · 水站管理'
  if (fresh) {
    flash('有新的订单待处理')
    if (notifications && 'Notification' in window && Notification.permission==='granted') {
      const notification=new Notification('清屿送水 · 新订单',{body:'有新的订单或配送任务，请查看工作台',tag:'water-orders'})
      notification.onclick=()=>{window.focus();navigate('orders')}
    }
  }
}
async function refresh(silent=false) {
  if (!token || busy || $('#editor').open) return
  const seq=++generation
  $('#refresh').disabled=true
  try {
    const pending=view==='overview' ? request('/orders?state=waiting&limit=4&signals=1') : request('/signals')
    const load = {
      overview:()=>Promise.all([request('/report'+since()),request('/dispatch-settings')]),
      orders:()=>request('/orders?state='+state+'&limit=21&offset='+offset),
      goods:()=>request('/products'),
      team:()=>Promise.all([request('/team'), readFiltered('/members',memberQuery,'q')]),
      security:()=>request('/security/events?offset='+offset+'&limit=21'),
      ledger:()=>readFiltered(filter.category==='recharges'?'/recharges':'/entries',filter,'ref'),
      offers:()=>request('/offers')
    }
    const [batch,result]=await Promise.all([pending, silent && !['overview','orders'].includes(view) ? null : load[view]()])
    if(seq!==generation||!token)return
    updatePending(batch.signals || [])
    if (result) {
      if (view==='overview') {
        const [report,settings]=result
        renderDispatch(settings);renderSummary(report.summary);renderReport(report);renderOrders(batch,true)
      }
      if (view==='orders') renderOrders(result,false)
      if (view==='team') {renderMembers(result[0]);renderDirectory(result[1])}
      if (view==='goods') renderProducts(result)
      if (view==='security') renderAudit(result)
      if (view==='ledger') renderJournal(result)
      if (view==='offers') renderOffers(result)
    }
    $('#stamp').textContent=clock(Date.now())+' 更新'
    $('#date').textContent=iso(Date.now()).slice(0,10).replace('-',' 年 ').replace('-',' 月 ')+' 日'
    $('#gate').hidden=true
    $('#desk').hidden=false
    $('#error').hidden=true
  } catch (err) {
    if (!token || !$('#gate').hidden) {
      if (token) endSession()
      flash(errorMessage(err))
    }
    else if (seq===generation) {
      $('#error').hidden=false
      $('#error').textContent=errorMessage(err)+'，请刷新后重试。'
    }
  } finally {
    if (seq===generation) $('#refresh').disabled=false
    $('#login button').disabled=false
  }
}
function navigate(next) {
  if(!token||busy||!tabs[next])return
  view=next
  offset=0
  $$('.view').forEach(panel=>{panel.hidden=panel.id!==next})
  $$('nav button').forEach(b=>b.setAttribute('aria-current',String(b.dataset.tab===next)))
  $('#heading').textContent=tabs[next]
  window.scrollTo(0,0)
  refresh()
}
function dialog(title,html,save,label='保存') {
  if (busy||!token) return
  generation++
  editing=save
  $('#title').textContent=title
  $('#fields').innerHTML=html
  $('#edit-error').textContent=''
  $('#save').textContent=label
  $('#editor').showModal()
}
const field = (label,k,value='',type='text',attrs='required') => `<label>${label}<input type="${type}" name="${k}" value="${esc(value)}" ${attrs}></label>`
const pair = (a,b)=>'<div class="pair">'+a+b+'</div>'
const select = (label,k,values,chosen)=>`<label>${label}<select required name="${k}">${Object.entries(values).map(([v,name])=>`<option value="${esc(v)}" ${v===chosen?'selected':''}>${esc(name)}</option>`).join('')}</select></label>`
function memberForm(existing) {
  const m=existing || {code:'',name:'',role:'courier'}
  const cfg = existing?'readonly required':'required minlength="12" maxlength="12" autocomplete="off"'
  dialog(existing?'调整成员':'授权成员',
    field('会员编号','code',m.code,'text',cfg)+field('员工称呼','name',m.name,'text','required maxlength="24"')+
    select('身份','role',{courier:'送水工',owner:'老板'},m.role)+
    '<p class="hint">请当面核对会员编号。老板可以查看全部配送、客户联系信息及经营数据。</p>',
    async data=>{
      data.code=data.code.trim().toUpperCase()
      if(!/^[A-Z2-7]{12}$/.test(data.code))throw Error('请核对会员编号')
      if(!window.confirm(`将 ${data.name}（${data.code}）授权为${roles[data.role]}？`))return false
      return changeRole(existing,data)
    },'确认授权')
}
function productForm(p) {
  const initial=p||{id:'',name:'',price:0,unit:'桶',category:'桶装水',spec:'',feature:'',description:'',position:products.length+1,returnable:false}
  dialog(p?'编辑商品':'新增商品',
    '<label>商品图（最大 5 MB）<input type="file" name="photo" accept="image/jpeg,image/png,image/webp"></label>'+
    '<img id="photo-preview" class="photo-preview" hidden alt="商品图片预览">'+
    (p?.imageKey?'<label class="remove-photo"><input type="checkbox" name="removePhoto">移除已上传的图片</label>':'')+
    (p?'':field('初始库存（留空不限量）','stock','','number','min="0" max="99999999" step="1"'))+
    field('商品名称','name',initial.name,'text','required maxlength="48"')+
    pair(field('编号','id',initial.id,'text',p?'readonly':'required maxlength="32" pattern="[a-z0-9][a-z0-9\\-]{0,31}" placeholder="如 spring-12"'),select('类别','category',{'桶装水':'桶装水','瓶装水':'瓶装水','配件':'配件'},initial.category))+
    pair(field('售价（元）','price',initial.price/100 || '','number','required min=".01" step=".01"'),field('单位','unit',initial.unit,'text','required maxlength="6"'))+
    pair(field('规格','spec',initial.spec,'text','required maxlength="48"'),field('标签','feature',initial.feature,'text','maxlength="30"'))+
    pair(field('排序','position',initial.position,'number','required min="0" max="99999"'),select('水桶回收','returnable',{'true':'需要换桶','false':'无需换桶'},String(initial.returnable)))+
    `<label>商品介绍<textarea name="description" maxlength="240">${esc(initial.description)}</textarea></label>`+
    (p?'':'<p class="hint">新商品先存为下架。请核对价格和图片后上架。</p>'),
    async data=>{
      const { photo, removePhoto, stock, ...fields }=data
      const input={...fields,price:cents(data.price),position:Number(data.position),returnable:data.returnable==='true',active:p?p.active:false}
      if (!p && stock!=='') input.stock=Number(stock)
      if (photo?.size) input.imageKey=await uploadPhoto(photo)
      else if (removePhoto) input.imageKey=''
      await request('/products'+(p?'/'+encodeURIComponent(p.id):''),p?'PUT':'POST',input)
    })
  const preview=$('#photo-preview')
  const original=imageURL(p?.imageKey)
  if (original) {preview.src=original;preview.hidden=false}
  $('#edit').elements.photo.onchange=e=>{
    const file=e.target.files[0]
    if (previewURL) URL.revokeObjectURL(previewURL)
    previewURL=file ? URL.createObjectURL(file) : ''
    if (previewURL || original) preview.src=previewURL || original
    preview.hidden=!file&&!original
    if (file && $('#edit').elements.removePhoto) $('#edit').elements.removePhoto.checked=false
  }
}
async function run(job,button) {
  if(busy||!token)return
  busy=true
  generation++
  button.disabled=true
  let updated=false
  try {
    const result=await job()
    if(result===false||!token)return
    if($('#editor').open)$('#editor').close()
    flash('已保存')
    updated=true
  } catch (err) {
    if($('#editor').open)$('#edit-error').textContent=errorMessage(err)
    else flash(errorMessage(err))
  } finally {
    busy=false
    if(button.id==='save' && $('#editor').open) button.textContent='保存'
    button.disabled=false
    if(updated)await refresh()
  }
}
async function handleOrder(button) {
  const o=orders.find(row=>row.id===button.dataset.order)
  if(!o)return
  const action=button.dataset.action
  const path='/orders/'+encodeURIComponent(o.id)+'/'+action
  if(action==='assign') {
    try {
      const data=await request('/team')
      if(!data.team.length)return flash('请先在「水站成员」中授权配送人员')
      const choices=Object.fromEntries(data.team.map(m=>[m.code,m.name+' · '+roles[m.role]]))
      dialog('选择配送人',`<p>${esc(o.address.area)} · ${esc(o.address.room)}</p>`+select('配送人','code',choices,o.extra.courier),
        form=>request(path,'POST',form),'确认指派')
    } catch(err){flash(errorMessage(err))}
    return
  }
  const confirmations={
    approve:'确认已联系顾客核实订单？通过后将按当前水站设置接单。',
    cancel:'确定取消此订单？已抵扣余额会退回，优惠券恢复原有效期。',
    dispatch:'确认由'+(o.extra.courierName || '老板（网页后台）')+'开始配送？',
    complete:'确认已送达？'+(o.extra.cashDue?'到付订单还需单独确认收款。':''),
    collect:'请核实已收到 '+currency(o.extra.cashDue)+'，确认后会记入流水。'
  }
  if(confirmations[action]&&!window.confirm(confirmations[action]))return
  await run(()=>request(path,'POST'),button)
}
$('#login').addEventListener('submit',event=>{
  event.preventDefault()
  if($('#login button').disabled)return
  if (!localMode) return
  $('#signed-type').textContent='本机联调'
  token=$('#credential').value.trim()
  $('#credential').value=''
  if(!token)return
  $('#login button').disabled=true
  navigate('overview')
})
$('#logout').onclick=()=>endSession()
$('#reviews').onclick=()=>{
  state='review'
  $$('#state button').forEach(el=>el.setAttribute('aria-pressed',String(el.dataset.value===state)))
  navigate('orders')
}
$('#refresh').onclick=()=>refresh()
$('#all-orders').onclick=()=>{
  state='active'
  $$('#state button').forEach(el=>el.setAttribute('aria-pressed',String(el.dataset.value===state)))
  navigate('orders')
}
$('#add-member').onclick=()=>memberForm()
$('#add-product').onclick=()=>productForm()
$('#csv').onclick=exportPage
$('#close').onclick=$('#cancel').onclick=()=>$('#editor').close()
$('#editor').onclose=()=>{ if(previewURL)URL.revokeObjectURL(previewURL);previewURL='';$('#fields').replaceChildren();editing=null;$('#refresh').disabled=false }
$('#edit').onsubmit=e=>{
  e.preventDefault()
  if(editing)run(()=>editing(Object.fromEntries(new FormData(e.target))),$('#save'))
}
$('#filter').onsubmit=e=>{
  e.preventDefault()
  filter=Object.fromEntries(new FormData(e.target))
  filter.ref=filter.ref.trim()
  offset=0
  refresh()
}
$('#program').onsubmit=e=>{
  e.preventDefault()
  const data=Object.fromEntries(new FormData(e.target))
  run(()=>{
    for(const k of Object.keys(data))data[k]=k==='days'?Number(data[k]):cents(data[k])
    if(data.bonus>data.recharge)throw Error('赠金不能超过充值本金')
    if(!confirm('保存活动设置？新规则将在后续符合条件的交易中生效。'))return false
    return request('/offers','PUT',data)
  },$('#program button'))
}
$('#coupon').onsubmit=e=>{
  e.preventDefault()
  const data=Object.fromEntries(new FormData(e.target))
  run(async()=>{
    data.amount=cents(data.amount);data.minimum=cents(data.minimum);data.days=Number(data.days)
    data.code=data.code.trim().toUpperCase()
    if(!confirm('确认给 '+data.code+' 发一张 '+currency(data.amount)+' 优惠券？'))return false
    const signature=JSON.stringify(data)
    if(couponAttempt?.signature!==signature)couponAttempt={signature,key:crypto.randomUUID().replaceAll('-','')}
    await request('/coupons','POST',data,couponAttempt.key)
    couponAttempt=null
    $('#coupon').reset()
  },$('#coupon button'))
}
$('#notify').onclick=async()=>{
  if(!('Notification' in window))return flash('当前浏览器不支持通知')
  notifications=!notifications&&await Notification.requestPermission()==='granted'
  $('#notify').textContent=notifications?'关闭浏览器新单提醒':'开启浏览器新单提醒'
  flash(notifications?'保持此页面打开即可接收提醒':'未开启浏览器提醒')
}
$('#desk').addEventListener('click',e=>{
  const b=e.target.closest('button')
  if(!b||busy||!token)return
  const d=b.dataset
  if(d.tab)return navigate(d.tab)
  if(d.value){
    $$('#'+b.parentElement.id+' button').forEach(el=>el.setAttribute('aria-pressed',String(el===b)))
    if(b.parentElement.id==='state')state=d.value
    else period=d.value
    offset=0;refresh()
  }
  if(d.move){offset=Math.max(0,offset+Number(d.move)*pageSize);refresh()}
  if(d.member!==undefined)memberForm(people[d.member])
  if(d.product!==undefined)productForm(products[d.product])
  if(d.stock!==undefined)stockForm(products[d.stock])
  if(d.customer!==undefined)memberAction(b,members[Number(d.customer)])
  if(d.remove!==undefined){
    const p=people[d.remove]
    if(confirm('撤销 '+p.name+' 的水站权限？顾客账号不受影响。'))run(()=>changeRole(p,{code:p.code,role:'customer',name:''}),b)
  }
  if(d.switch!==undefined){
    const p=products[d.switch]
    if(confirm((p.active?'下架':'上架')+'「'+p.name+' · '+p.spec+'」？'))run(()=>request('/products/'+encodeURIComponent(p.id)+'/status','POST',{active:!p.active}),b)
  }
  if(d.order)handleOrder(b)
})
setInterval(()=>{if(token&&!$('#desk').hidden&&(!document.hidden||notifications))refresh(true)},10000)
