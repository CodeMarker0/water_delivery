const rules = require('./rules')
const previewRules = { ...rules }
const categories = ['全部', '桶装水', '瓶装水', '配件']
const depositAmount = money(rules.depositPerBarrel)

const products = [
  {
    id: 'island', name: '清屿天然山泉水', category: '桶装水', unit: '桶',
    spec: '18.9L / 桶', feature: '循环桶', price: 1800, returnable: true,
    description: '适合家用饮水机。送水时可用同款空桶换水，每少 1 个空桶需付 ' + depositAmount + ' 元押金。'
  },
  {
    id: 'spring', name: '农夫山泉饮用天然水', category: '桶装水', unit: '桶',
    spec: '5L / 桶', feature: '免押金', price: 1000,
    description: '带提手的小桶装，适合日常饮用和做饭。一次性包装，无需回收空桶。'
  },
  {
    id: 'pure', name: '怡宝饮用纯净水', category: '瓶装水', unit: '箱',
    spec: '555mL × 24 瓶', feature: '整箱装', price: 3200,
    description: '每箱 24 瓶，每瓶 555mL。独立瓶装，适合办公、来客或外出携带。'
  },
  {
    id: 'island-small', name: '清屿天然山泉水', category: '桶装水', unit: '桶',
    spec: '12L / 桶', feature: '免押金', price: 1500,
    description: '带提手的家庭装，适合厨房和茶室。一次性包装，无需回收空桶。'
  },
  {
    id: 'spring-case', name: '农夫山泉饮用天然水', category: '瓶装水', unit: '箱',
    spec: '550mL × 24 瓶', feature: '整箱装', price: 3600,
    description: '每箱 24 瓶，每瓶 550mL。整箱配送，方便家庭和办公室备水。'
  },
  {
    id: 'pump', name: '电动抽水器', category: '配件', unit: '个',
    spec: 'USB 充电', feature: '适配 18.9L 桶', price: 2900,
    description: '适配清屿 18.9L 循环桶，轻按顶部按钮即可取水。含抽水器、软管和充电线。'
  }
].map(item => ({
  ...item, image: '/assets/products/' + item.id + '.jpg', amount: money(item.price)
}))

const covers = [
  { id: 'island', title: '清屿山泉', sub: '天然山泉水 · 18.9L', color: '#cfe6fc' },
  { id: 'spring', title: '农夫山泉', sub: '饮用天然水 · 5L', color: '#f5e9dc' },
  { id: 'pure', title: '怡宝纯净水', sub: '555mL × 24 瓶', color: '#e9f7ef' }
].map(cover => ({
  ...cover, image: '/assets/covers/' + cover.id + '.jpg', amount: product(cover.id).amount
}))

const previewProducts = products.slice()
const previewCovers = covers.slice()

function imageFor(id) {
  const known = previewProducts.find(p => p.id === id)
  return known ? known.image : '/assets/icons/water-active.png'
}

function applyProducts(rows, policy, base = '') {
  const fresh = rows.map(p => ({
    ...p, image: base && /^[a-z0-9][a-z0-9-]{0,63}$/.test(p.id)
      ? base + '/products/' + p.id + '.jpg' : imageFor(p.id), amount: money(p.price)
  }))
  const nextCovers = previewCovers.filter(c => fresh.some(p => p.id === c.id))
    .map(c => {
      const item = fresh.find(p => p.id === c.id)
      const original = previewProducts.find(p => p.id === c.id)
      const unchanged = item.name === original.name && item.spec === original.spec
      return { ...c, title: unchanged ? c.title : item.name, sub: unchanged ? c.sub : item.spec,
        image: base ? base + '/covers/' + c.id + '.jpg' : c.image, amount: item.amount }
    })
  products.splice(0, products.length, ...fresh)
  covers.splice(0, covers.length, ...nextCovers)
  for (const key of Object.keys(previewRules)) {
    if (Number.isInteger(policy[key])) rules[key] = policy[key]
  }
}

function useBundledImage(id, cover) {
  const current = cover ? covers.find(c => c.id === id) : product(id)
  if (!current || !current.image.startsWith('https://')) return false
  const bundled = cover && previewCovers.find(c => c.id === id)
  current.image = bundled ? bundled.image : imageFor(id)
  return true
}

function resetProducts() { applyProducts(previewProducts, previewRules) }

function money(fen) {
  return (fen / 100).toFixed(2).replace(/\.00$/, '')
}

function product(id) {
  return products.find(p => p.id === id)
}

function step(items, id, delta) {
  if (!product(id) || !Number.isInteger(delta)) return items
  const next = { ...items }
  const quantity = Math.min(rules.quantityLimit, (items[id] || 0) + delta)
  if (quantity > 0) next[id] = quantity
  else delete next[id]
  return next
}

function summarize(items, returned) {
  let count = 0
  let subtotal = 0
  let barrels = 0
  const lines = []
  for (const item of products) {
    const qty = items[item.id]
    if (!Number.isInteger(qty) || qty <= 0 || qty > rules.quantityLimit) continue
    count += qty
    subtotal += item.price * qty
    if (item.returnable) barrels += qty
    lines.push({ ...item, qty, lineAmount: money(qty * item.price) })
  }
  const returns = returned === undefined ? barrels : Math.max(0, Math.min(barrels, Math.floor(returned) || 0))
  const deposit = (barrels - returns) * rules.depositPerBarrel
  return {
    lines, count, barrels, returns, subtotal: money(subtotal), deposit: money(deposit),
    total: money(subtotal + deposit)
  }
}

function normalize(word) {
  return word.toLowerCase().replace(/毫升/g, 'ml').replace(/升/g, 'l')
    .replace(/[\s·/]/g, '').replace(/[x*]/g, '×')
}

function matches(word) {
  const keyword = normalize(word)
  if (!keyword) return []
  return products.filter(item => {
    const brand = item.name.startsWith('清屿') ? '清屿山泉' : ''
    return [brand, item.name, item.spec, item.category, item.feature].some(s => normalize(s).includes(keyword))
  })
}

module.exports = {
  categories, products, product, covers, step, summarize, matches, money, imageFor, applyProducts, resetProducts, useBundledImage,
  get limit() { return rules.quantityLimit },
  get depositAmount() { return money(rules.depositPerBarrel) }
}
