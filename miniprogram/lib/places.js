// Only resolve explicit place names. The result is a viewport, never a drop-off.
let index
const strip = value => String(value || '').slice(0, 100).replace(/[\s,，、·/.\-:：]+/g, '').replace(/^中国(?:大陆)?/, '')
const short = name => name && name.replace(/(?:特别行政区|维吾尔自治区|壮族自治区|回族自治区|自治区|自治州|地区|[省市区县旗盟])$/, '')
const municipalities = ['11', '12', '31', '50', '81', '82']

function places() {
  if (index) return index
  const byCode = new Map()
  for (const line of require('./places-data')) {
    const [code, name, lat, lng] = line.split(',')
    byCode.set(code, { code, name, latitude: Number(lat) / 1000, longitude: Number(lng) / 1000 })
  }
  const buckets = new Map(), all = []
  for (const item of byCode.values()) {
    const { name, code } = item
    const top = code.slice(0, 2)
    const province = byCode.get(top + '0000')
    const city = byCode.get(code.slice(0, 4) + '00')
    if (city && city !== item && city.name === name) continue
    const parents = [province, city].filter((v, i, a) => v && v !== item && a.indexOf(v) === i)
    const level = item === province ? (municipalities.includes(top) ? 'city' : 'province') : item === city ? 'city' : 'district'
    const names = parents.map(v => v.name).concat(name)
    const entry = { ...item, level, label: names.join(' · '), path: names.join(''),
      compact: names.map(short).join(''), scale: level === 'district' ? 13 : level === 'city' ? 11 : 7 }
    // The municipality's administrative office is far east of central Beijing.
    if (code === '110000') {
      for (const axis of ['latitude', 'longitude']) entry[axis] = (byCode.get('110101')[axis] + byCode.get('110102')[axis]) / 2
    }
    all.push(entry)
    // Match "浙江省杭州市西湖区", "杭州西湖区", and "西湖区", keeping
    // all candidates when names are shared by more than one jurisdiction.
    let prefixes = ['']
    for (const parent of parents) {
      const alias = short(parent.name)
      prefixes = prefixes.concat(prefixes.map(p => p + parent.name), prefixes.map(p => p + alias))
    }
    for (const key of new Set(prefixes.map(p => p + name))) {
      const head = key.slice(0, 2)
      if (!buckets.has(head)) buckets.set(head, [])
      buckets.get(head).push({ key, entry })
    }
  }
  index = { all, buckets }
  return index
}

function candidates(text) {
  const q = strip(text)
  if (q.length < 2) return []
  const bucket = places().buckets.get(q.slice(0, 2)) || []
  let len = 0
  const matches = []
  for (const { key, entry } of bucket) {
    if (key.length < len || !q.startsWith(key)) continue
    if (key.length > len) { matches.length = 0; len = key.length }
    matches.push(entry)
  }
  return matches
}

function infer(text, center) {
  const choices = candidates(text).filter(v => v.level !== 'province')
  if (choices.length === 1) return choices[0]
  if (choices.length > 1 && center) {
    const nearby = choices.filter(p => Math.abs(p.latitude - center.latitude) < 0.4 && Math.abs(p.longitude - center.longitude) < 0.5)
    if (nearby.length === 1) return nearby[0]
  }
  return null
}

function search(text) {
  const q = strip(text)
  if (!q) return []
  const matches = candidates(q)
  const results = []
  for (const item of places().all) {
    const { path, compact, name } = item
    let rank = 0
    if (name === q || q === path || q === compact) rank = 6
    else if (short(name) === q || matches.includes(item)) rank = 5
    else if (name.startsWith(q) || compact.endsWith(q)) rank = 4
    else if (path.includes(q) || compact.includes(q)) rank = 3
    else if (q.length > 2 && path.endsWith(q.replace(/[省市区县]/g, ''))) rank = 1
    if (rank) results.push({ rank, item })
  }
  return results.sort((a, b) => b.rank - a.rank || a.item.label.length - b.item.label.length)
    .slice(0, 8).map(({ item }) => item)
}

module.exports = { infer, search }
