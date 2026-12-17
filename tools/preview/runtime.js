// Local review only. Screen views are compiled from WXML using WeChat Developer Tools.
const el = (id) => document.getElementById(id)
const phone = el('phone'),
  viewport = el('viewport'),
  tabs = el('tabs')
const stack = [],
  lib = {},
  tabsCache = {},
  viewCache = {}
let W,
  H,
  S,
  B,
  hideTabs = false,
  toastTimer
const current = () => stack[stack.length - 1]
const getCurrentPages = () => stack.slice()
const scale = (input) =>
  String(input)
    .replace(
      /([-\d.]+)rpx/g,
      (_, n) => (Math.abs(n) == 1 ? n * 0.5 : Math.round(((n * W) / 750) * 100) / 100) + 'px'
    )
    .replace(/([\d.]+)vh/g, (_, n) => (n * H) / 100 + 'px')
function layout() {
  const desktop = innerWidth > 540
  W = desktop ? 390 : innerWidth
  H = desktop ? 844 : innerHeight
  S = H / W > 1.9 ? 47 : 24
  B = H / W > 1.9 ? 34 : 0
  Object.assign(phone.style, {
    width: W + 'px',
    height: H + 'px',
    transform: 'scale(' + (desktop ? Math.min(1, (innerHeight - 34) / H) : 1) + ')'
  })
  el('topline').style.height = S + 'px'
  el('capsule').style.top = S + 6 + 'px'
  el('indicator').hidden = !B
  const page = current()
  if (page) {
    const nav = load('lib/ui').metrics()
    page.setData({ nav, inset: Math.max(0, Math.round(nav.total + 6 - W * 0.215)) })
    draw()
  }
}
function styleOf(route) {
  return scale(styles.common + '\n' + styles[route]).replace('env(safe-area-inset-bottom, 0px)', B + 'px')
}
function load(route) {
  if (lib[route]) return lib[route]
  const module = { exports: {} }
  const require = (dep) => load(new URL(dep, 'https://offline.local/' + route).pathname.slice(1))
  modules[route](module, require, (config) => {
    module.exports = config
  })
  return (lib[route] = module.exports)
}
const wx = {
  getWindowInfo: () => ({ windowWidth: W, windowHeight: H, statusBarHeight: S }),
  getMenuButtonBoundingClientRect: () => ({ top: S + 6, left: W - 93, height: 32 }),
  getStorageSync(key) {
    try {
      return JSON.parse(localStorage.getItem('wx-review-' + key))
    } catch {
      return null
    }
  },
  setStorageSync(key, data) {
    try {
      localStorage.setItem('wx-review-' + key, JSON.stringify(data))
    } catch {}
  },
  navigateTo({ url }) {
    openPage(url)
  },
  redirectTo({ url }) {
    openPage(url, 'replace')
  },
  switchTab({ url }) {
    openPage(url, 'tab')
  },
  navigateBack({ delta = 1 } = {}) {
    leave()
    while (delta-- && stack.length > 1) stack.pop().onUnload?.()
    entry(current())
  },
  hideKeyboard() {
    document.activeElement.blur()
  },
  hideTabBar() {
    hideTabs = true
    requestDraw()
  },
  showTabBar() {
    hideTabs = false
    requestDraw()
  },
  showToast({ title, duration = 1700 }) {
    const t = el('toast')
    t.innerText = title
    t.style.display = 'block'
    clearTimeout(toastTimer)
    toastTimer = setTimeout(() => (t.style.display = 'none'), duration)
  },
  setClipboardData({ data, success }) {
    navigator.clipboard
      ?.writeText(data)
      .then(() => success?.({}))
      .catch(() => this.showToast({ title: '请在小程序中复制' }))
  },
  showModal({ title, content, cancelText, confirmText, success, confirmColor, showCancel = true }) {
    const d = el('dialog')
    d.style.display = 'flex'
    d.querySelector('strong').textContent = title
    d.querySelector('p').textContent = content
    const [no, yes] = d.querySelectorAll('button')
    no.textContent = cancelText || '取消'
    no.hidden = !showCancel
    yes.textContent = confirmText || '确定'
    yes.style.color = confirmColor || '#087af6'
    const reply = (confirm) => {
      d.style.display = 'none'
      success?.({ confirm, cancel: !confirm })
    }
    no.onclick = () => reply(false)
    yes.onclick = () => reply(true)
  }
}
function leave() {
  viewport.querySelectorAll('wx-swiper').forEach(stopSwiper)
  const p = current()
  if (p) {
    p._scroll = viewport.scrollTop
    p.onHide?.()
  }
  hideTabs = false
}
function entry(p) {
  viewport.replaceChildren()
  p.onShow?.()
  draw()
  viewport.scrollTop = p._scroll || 0
}
function openPage(url, mode = 'push') {
  const [raw, query = ''] = url.replace(/^\//, '').split('?')
  const route = raw.endsWith('/index') ? raw : 'pages/' + raw + '/index'
  if (!modules[route]) return
  leave()
  if (mode === 'tab') {
    while (stack.length) {
      const old = stack.pop()
      if (!tabsCache[old.route]) old.onUnload?.()
    }
  }
  if (mode === 'replace') stack.pop()?.onUnload?.()
  let p = tabsCache[route]
  if (!p) {
    const spec = load(route)
    p = {
      ...spec,
      route,
      data: JSON.parse(JSON.stringify(spec.data || {})),
      setData(data, cb) {
        Object.assign(this.data, data)
        if (this === current()) requestDraw()
        if (cb) queueMicrotask(() => cb.call(this))
      }
    }
    if (app.tabBar.list.some((item) => item.pagePath === route)) tabsCache[route] = p
    stack.push(p)
    p.onLoad?.(Object.fromEntries(new URLSearchParams(query)))
  } else stack.push(p)
  entry(p)
}
function tabbar(p) {
  const shown = !hideTabs && Boolean(tabsCache[p.route])
  if (!shown) {
    tabs.hidden = true
    viewport.style.bottom = '0px'
    phone.style.setProperty('--bottom', '0px')
    return
  }
  const height = 52 + B
  viewport.style.bottom = height + 'px'
  phone.style.setProperty('--bottom', height + 'px')
  tabs.hidden = false
  tabs.style.height = height + 'px'
  if (tabs.dataset.route === p.route) return
  tabs.dataset.route = p.route
  tabs.replaceChildren()
  app.tabBar.list.forEach(({ pagePath, text, iconPath, selectedIconPath }) => {
    const btn = document.createElement('button'),
      img = new Image(),
      on = pagePath === p.route
    img.src = assets['/' + (on ? selectedIconPath : iconPath)]
    btn.style.color = on ? app.tabBar.selectedColor : app.tabBar.color
    btn.append(img, text)
    btn.onclick = () => {
      if (!on) openPage(pagePath, 'tab')
    }
    tabs.append(btn)
  })
}
function fire(node, key, detail = {}) {
  const fn = node._attrs?.['catch' + key] || node._attrs?.['bind' + key]
  if (fn) current()[fn]({ currentTarget: node, target: node, detail })
}
// The native swiper handles autoplay itself. Mirror its WXML settings in the offline preview.
function stopSwiper(node) {
  clearTimeout(node._autoplayTimer)
  node._autoplayTimer = null
}
function playSwiper(node) {
  const a = node._attrs
  if (!a.autoplay || node.children.length < 2 || node._dragging || document.hidden || !node.isConnected) {
    stopSwiper(node)
    return
  }
  if (node._autoplayTimer) return
  node._autoplayTimer = setTimeout(() => {
    node._autoplayTimer = null
    if (!node.isConnected || document.hidden || node._dragging || !node._attrs.autoplay) return
    const next = Number(node._attrs.current) + 1
    if (next < node.children.length || node._attrs.circular) {
      fire(node, 'change', { current: next % node.children.length, source: 'autoplay' })
    }
  }, Number(a.interval) || 5000)
}
function events(node, tag) {
  node.addEventListener('pointerdown', (e) => {
    if (!node._attrs?.bindtouchstart || e.target.closest('wx-button')) return
    node.setPointerCapture(e.pointerId)
    const emit = (key, pt) => current()[node._attrs[key]]({ touches: [{ clientY: pt.clientY }] })
    emit('bindtouchstart', e)
    node.onpointermove = (pt) => emit('catchtouchmove', pt)
    node.onpointerup = (pt) => {
      node.onpointermove = null
      emit('bindtouchend', pt)
    }
    node.onpointercancel = (pt) => {
      node.onpointermove = null
      emit('bindtouchcancel', pt)
    }
  })
  node.addEventListener('click', (e) => {
    const a = node._attrs
    if (!a || node._swiped || !node.isConnected) return
    if (a.catchtap || a.bindtap || tag === 'wx-switch') e.stopPropagation()
    if (tag === 'wx-switch' && !a.disabled) fire(node, 'change', { value: !a.checked })
    else fire(node, 'tap')
  })
  node.addEventListener('pointerdown', (e) => {
    if (node._attrs?.catchtap) e.stopPropagation()
    const c = node._attrs?.hoverClass
    if (c) {
      node.classList.add(c)
      setTimeout(() => node.classList.remove(c), 135)
    }
  })
  if (tag === 'input' || tag === 'textarea') {
    for (const key of ['input', 'blur', 'focus'])
      node.addEventListener(key, () => fire(node, key, { value: node.value }))
    node.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') fire(node, 'confirm', { value: node.value })
    })
  }
  if (tag === 'wx-swiper') {
    let start = 0
    node.addEventListener(
      'pointerdown',
      (e) => {
        start = e.clientX
        node._swiped = false
        node._dragging = true
        stopSwiper(node)
      },
      true
    )
    node.addEventListener('pointerup', (e) => {
      if (!node._dragging) return
      node._dragging = false
      const dx = e.clientX - start
      if (Math.abs(dx) > 34) {
        node._swiped = true
        const len = node.children.length
        fire(node, 'change', { current: (Number(node._attrs.current) + (dx < 0 ? 1 : -1) + len) % len })
      }
      playSwiper(node)
    })
    const cancelDrag = () => {
      node._dragging = false
      playSwiper(node)
    }
    node.addEventListener('pointercancel', cancelDrag)
    node.addEventListener('pointerleave', cancelDrag)
    node.addEventListener(
      'click',
      (e) => {
        if (node._swiped) e.stopPropagation()
      },
      true
    )
  }
}
function patch(parent, children) {
  let index = 0
  for (const child of children || []) {
    if (child === null || child === undefined) continue
    let node = parent.childNodes[index++]
    const tag =
      typeof child === 'object'
        ? { 'wx-input': 'input', 'wx-textarea': 'textarea' }[child.tag] || child.tag
        : '#text'
    if (!node || node.nodeName.toLowerCase() !== tag) {
      const fresh = tag === '#text' ? document.createTextNode('') : document.createElement(tag)
      if (node) node.replaceWith(fresh)
      else parent.append(fresh)
      node = fresh
      if (tag !== '#text') events(node, tag)
    }
    if (tag === '#text') {
      if (node.data !== String(child)) node.data = String(child)
      continue
    }
    const a = child.attr || {},
      old = node._attrs || {}
    node._attrs = a
    if (a.class !== old.class) node.className = a.class || ''
    if (a.style !== old.style) node.style.cssText = scale(a.style || '')
    node.hidden = Boolean(a.hidden)
    if (a.bindtap || a.catchtap || tag === 'wx-button') node.setAttribute('role', 'button')
    if (a.ariaLabel) node.setAttribute('aria-label', a.ariaLabel)
    for (const k of Object.keys(a)) if (k.startsWith('data-')) node.setAttribute(k, a[k])
    if (tag === 'wx-image' && a.src !== old.src) {
      node.style.backgroundImage = 'url("' + (assets[a.src] || '') + '")'
      node.style.backgroundSize = a.mode === 'aspectFill' ? 'cover' : 'contain'
    }
    if (tag === 'wx-switch') node.classList.toggle('on', !!a.checked)
    if (tag === 'input' || tag === 'textarea') {
      node.placeholder = a.placeholder || ''
      node.maxLength = Number(a.maxlength) || 140
      if (a.type === 'number') node.inputMode = 'numeric'
      if (node.value !== String(a.value || '')) node.value = a.value || ''
      if (a.focus && !old.focus) setTimeout(() => node.focus(), 30)
      continue
    }
    patch(node, child.children)
    if (tag === 'wx-scroll-view' && a.scrollIntoView !== old.scrollIntoView) node.scrollTop = 0
    if (tag === 'wx-swiper') {
      Array.from(node.children).forEach(
        (item, i) => (item.style.transform = 'translateX(' + 100 * (i - a.current) + '%)')
      )
      if (a.current !== old.current || a.interval !== old.interval) stopSwiper(node)
      playSwiper(node)
    }
  }
  while (parent.childNodes.length > index) parent.lastChild.remove()
}
let scheduled = false
function requestDraw() {
  if (scheduled) return
  scheduled = true
  queueMicrotask(() => {
    scheduled = false
    draw()
  })
}
function draw() {
  const p = current()
  if (!p) return
  const css = styleOf(p.route) + '\n.basket-wrap{bottom:var(--bottom)}'
  if (el('wxss').textContent !== css) el('wxss').textContent = css
  tabbar(p)
  const render = viewCache[p.route] || (viewCache[p.route] = $gwx('./' + p.route + '.wxml'))
  patch(viewport, [render(p.data)])
}
viewport.addEventListener('scroll', () => current()?.onPageScroll?.({ scrollTop: viewport.scrollTop }))
document.addEventListener('visibilitychange', () => viewport.querySelectorAll('wx-swiper').forEach(playSwiper))
window.addEventListener('resize', layout)
window.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return
  if (el('dialog').style.display === 'flex') el('dialog').querySelector('button').click()
  else if (current().data.sheet) current().closeSheet()
  else if (stack.length > 1) wx.navigateBack()
})
layout()
openPage('home', 'tab')
