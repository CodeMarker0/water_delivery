// Local-only parsing of a single delivery contact. Never send the pasted
// message to a geocoder, analytics service or a storage API.
const fields = [
  ['name', '收货人姓名|收件人姓名|收货姓名|收件姓名|收货人(?!地址|电话|手机)|收件人(?!地址|电话|手机)|联系人(?!电话|手机)|姓名'],
  ['phone', '收货人电话|收件人电话|收货人手机|收件人手机|联系人电话|联系人手机|联系手机|联系电话|收货电话|收件电话|手机号码|电话号码|手机号|手机|电话|联系方式'],
  ['region', '所在地区|所在区域|所属地区|省市区|所在省市|地区'],
  ['area', '收货人地址|收件人地址|收件地址|收货地址|所在地址|配送地址|寄送地址|地址信息|寄件地址|街道地址|小区名称|小区名|地址'],
  ['room', '楼栋门牌号|楼号门牌|楼栋门牌|门牌号码|门牌号|房间号|房号'],
  ['detail', '详细收货地址|详细地址|地址详情|详细住址|住址'],
  ['ignore', '邮政编码|邮编|快递单号|订单编号|订单号|买家留言|备注|地址标签']
]
const fieldPattern = new RegExp('(?:【|\\[)?(' + fields.map(pair => pair[1]).join('|') +
  ')(?:】|\\])?\\s*(?::|：|=|\\s+)\\s*', 'g')
const labelMap = fields.map(([key, labels]) => [key, new RegExp('^(?:' + labels + ')$')])
const mobile = /(^|[^\d])(?:(?:\+?86|0086)[ \t-]*)?(1[3-9](?:[ \t-]*\d){9})(?!\d)/g
const province = /^(.*?)(?=北京[市 ]|上海[市 ]|天津[市 ]|重庆[市 ]|(?:河北|山西|辽宁|吉林|黑龙江|江苏|浙江|安徽|福建|江西|山东|河南|湖北|湖南|广东|海南|四川|贵州|云南|陕西|甘肃|青海)省|内蒙古|广西|西藏|宁夏|新疆)/
const region = /^(?:北京|上海|天津|重庆|河北|山西|辽宁|吉林|黑龙江|江苏|浙江|安徽|福建|江西|山东|河南|湖北|湖南|广东|海南|四川|贵州|云南|陕西|甘肃|青海|内蒙古|广西|西藏|宁夏|新疆)$/
const place = /省|市|区|县|镇|乡|路|街|道|巷|村|花园|新城|家园|小区|苑|公寓|广场|大厦|大楼|中心|大院|小镇|小筑|小屋|别墅|学校|公司|大学|小店|园区|商场|超市|酒店|宿舍|家属院|社区|前台|物业|单元|小组|号楼|新村|快递/
const roomStart = /(?:第?(?:[A-Za-z]{1,2}\d{0,3}|[0-9一二三四五六七八九十百零甲乙丙丁]+[A-Za-z]?)(?:号|#)?(?:楼(?!盘|下)|栋|幢|单元|座|梯|室|层|房)|(?:东|西|南|北)门(?:岗|口|卫)?$|[A-Za-z0-9]+[-/]\d{1,3}[-/]\d{2,5}$|[A-Za-z][-/]\d{2,5}$)/
const trim = val => (val || '').replace(/^[，,、:：;；|\s]+|[，,、:：;；|\s]+$/g, '')
const parts = value => trim(value).split(/[，,、:：;；|\s]+/).filter(Boolean)

function person(raw, explicit) {
  const val = trim(raw).replace(/^[【[(（]|[】\])）]$/g, '')
  if (!val || val.length > 15 || /^(?:家|中国|大陆|先生|女士|联系人|收货|收件|收件人|姓名|电话|手机|公司|学校|地址|默认|默认地址|男|女)$/.test(val)) return ''
  if (explicit) return /^[\u3400-\u9fffA-Za-z·.' -]{1,15}$/.test(val) ? val : ''
  if (region.test(val) || place.test(val) || /[弄座号楼栋幢室层门园里馆部店站校厦组院]$/.test(val)) return ''
  return /^(?:[\u3400-\u9fff·]{1,5}|[A-Za-z]{2,15})$/.test(val) ? val : ''
}

function splitPlace(chunks, room) {
  const tokens = [].concat(...chunks.map(parts)).filter(item => !/^(?:中国|中国大陆|默认地址|\[默认\]|【默认】|邮编|\d{6})$/.test(item))
  const full = tokens.join('').replace(/^(北京|上海|天津|重庆)市?\1市/, '$1市').replace(/^中国(?=.{2,}?(?:省|市|自治区))/, '')
  if (room) return { area: full, room: trim(room) }
  // Preserve the boundary between an English building name and its unit (SOHO A座).
  const match = roomStart.exec(full)
  let cut = match && match.index > 0 ? match.index : -1
  if (cut > 0 && /[A-Za-z]/.test(full[cut - 1])) {
    const boundary = tokens.map((_, i) => tokens.slice(0, i).join('').length)
      .find(pos => pos > cut && pos < cut + match[0].length && /^[a-zA-Z]\d*(?:栋|幢|座)/.test(full.slice(pos)))
    if (boundary) cut = boundary
  }
  if (cut < 0) {
    const last = tokens[tokens.length - 1]
    if (tokens.length > 1 && /^(?:[A-Za-z]?\d{2,5}|[A-Za-z0-9]+[-/]\d{2,5}|前台|门卫|门口|收发室|物业中心|服务台)$/.test(last)) cut = full.length - last.length
    else {
      const suffix = full.match(/(?:小区|花园|公寓|大厦|广场|小区东门|家园|新村|中心|苑|园|城|府|号院|号)([A-Za-z]?\d{2,5}(?:室|房)?|前台|门卫|收发室)$/)
      if (suffix) cut = full.length - suffix[1].length
    }
  }
  return cut > 0 ? { area: full.slice(0, cut), room: full.slice(cut) } : { area: full, room: '' }
}

function parseAddress(source) {
  const raw = String(source || '').trim()
  if (!raw || raw.length > 600) return { error: raw ? '内容过长，请只粘贴一份收货信息' : '请先粘贴收货信息' }
  const numbers = []
  const text = raw.replace(/[！-～]/g, ch => String.fromCharCode(ch.charCodeAt(0) - 65248))
    .replace(/[\u200b-\u200f\ufeff]/g, '').replace(/[\u3000\u00a0]/g, ' ')
    .replace(/[\u0001\u0002]/g, ' ').replace(/[‐‑‒–—]/g, '-')
    .replace(/(\d)\s*号\s*楼/g, '$1号楼')
    .replace(/(?:【|\[)(收货人姓名|收件人姓名|姓名|收货人|联系人|收件人|联系方式|手机号码|联系电话|电话号码|手机号|电话|手机|地址|收货地址|收件地址|所在地区|详细地址|门牌号|邮编)(?:】|\])/g, '$1:')
    .replace(/(收货地址|收件地址|收件人|收货人|联系人|联系电话|详细地址|门牌号)(?=[\u3400-\u9fffA-Za-z0-9])/g, (match, key, index, source) => /^(?:电话|姓名|地址|手机)/.test(source.slice(index + key.length)) ? key : key + ':')
    .replace(mobile, (_, lead, number) => {
      numbers.push(number.replace(/\D/g, ''))
      return lead + ' \u0001 '
    })
  if (numbers.length > 1) return { error: '识别到多个手机号，请一次只粘贴一位收货人' }
  if (/(?:1[3-9]\d)[*\s·xX]{3,}\d{2,}/.test(text)) return { error: '手机号已隐藏，请填写完整号码' }
  const result = {}
  if (numbers.length) result.phone = numbers[0]
  const sections = []
  let last = 0, field = ''
  fieldPattern.lastIndex = 0
  let m
  while ((m = fieldPattern.exec(text))) {
    sections.push([field, text.slice(last, m.index)])
    last = fieldPattern.lastIndex
    const kind = labelMap.find(([, pattern]) => pattern.test(m[1]))
    field = kind ? kind[0] : ''
  }
  sections.push([field, text.slice(last)])
  const loose = [], areas = [], details = [], rooms = []
  for (const [key, rawVal] of sections) {
    const val = trim(rawVal.replace(/\u0001/g, ' '))
    if (key === 'ignore') continue
    if (key === 'phone' && val && !rawVal.includes('\u0001') && /[0-9*]/.test(val)) return { error: '请核对收货人的 11 位手机号' }
    if (key === 'name' && val) {
      const items = parts(val)
      const single = items.length === 1 || /^[a-zA-Z.' -]{1,15}$/.test(val) && !rawVal.includes('\u0001')
      const name = single ? person(val, true) : person(items[0], true)
      if (name && result.name && result.name !== name) return { error: '收货人不唯一，请分开填写' }
      if (name) result.name = name
      if (!single || !name) loose.push(...items.slice(name ? 1 : 0))
    } else if (key === 'area' || key === 'region') areas.push(val)
    else if (key === 'detail') details.push(val)
    else if (key === 'room') rooms.push(val)
    else loose.push(...parts(rawVal))
  }
  const phoneAt = loose.indexOf('\u0001')
  if (!result.name && (numbers.length || areas.length || details.length)) {
    const indexes = phoneAt < 0 ? [0,loose.length - 1] : [phoneAt-1,phoneAt+1,0,loose.length-1]
    for (const index of indexes) {
      const name = person(loose[index], false)
      if (name) { result.name = name; loose.splice(index,1); break }
    }
    if (!result.name && phoneAt > 0) {
      const before = loose[phoneAt - 1]
      const tail = /(?:室|层|房|\d)([王李张刘陈杨赵黄周吴徐孙胡朱马郭何林罗高郑梁谢宋唐许韩冯邓曹彭曾肖田董潘袁蔡蒋余杜叶程苏魏吕丁沈任卢钟汪崔付范金方石白贾孟熊秦邱江尹薛闫段雷侯龙史陶贺顾毛郝龚邵万钱严赖陆傅][\u3400-\u9fff]{1,2})$/.exec(before)
      const name = tail && person(tail[1], false)
      if (name && /楼|栋|幢|单元|座|层|室|房/.test(before)) {
        result.name = name
        loose[phoneAt - 1] = before.slice(0, -name.length)
      }
    }
    if (!result.name) {
      const i = loose.findIndex(value => province.test(value))
      const name = i < 0 ? '' : person(province.exec(loose[i])[1], false)
      if (name) { result.name = name; loose[i] = loose[i].slice(name.length) }
    }
  }
  const rest = loose.filter(t => t !== '\u0001' && !/^(\+86|男|女|国内|中国|默认)$/.test(t))
  const pieces = areas.length || details.length ? areas.concat(details, rest) : rest
  const { area, room } = splitPlace(pieces, rooms.join(''))
  if (area && (place.test(area) || areas.length || details.length || (numbers.length && !!room))) result.area = area
  if (room) result.room = room
  if (area && result.area && areas.length && details.length && !room && !rooms.length && details.join('') && !place.test(details.join(''))) {
    result.area = parts(areas.join('')).join('')
    result.room = trim(details.join(''))
  }
  if ((result.area || '').length > 40 || (result.room || '').length > 60) return { error: '地址较长，请分开填写所在地址与楼栋门牌' }
  if (!Object.keys(result).length) return { error: '未识别到收货信息，请检查后重试' }
  return { fields: result }
}
module.exports = { parseAddress }
