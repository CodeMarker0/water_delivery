const alerts = require('../../lib/staff-alerts')

Component({
  properties: { top: Number },
  data: { message: null },
  lifetimes: {
    attached() { this.watch() },
    detached() { this.stop() }
  },
  pageLifetimes: {
    show() { this.watch() },
    hide() { this.stop(); this.dismiss() }
  },
  methods: {
    watch() {
      if (this.unsubscribe) this.unsubscribe()
      this.unsubscribe = alerts.listen(message => {
        this.setData({ message })
        clearTimeout(this.timer)
        this.timer = setTimeout(() => this.dismiss(), 7200)
      })
    },
    stop() {
      if (this.unsubscribe) this.unsubscribe()
      this.unsubscribe = null
      clearTimeout(this.timer)
    },
    dismiss() {
      if (this.data.message) this.setData({ message: null })
      clearTimeout(this.timer)
    },
    open() {
      const message = this.data.message
      this.dismiss()
      if (!message || message.kind === 'preview') return
      const stack = getCurrentPages()
      const page = stack[stack.length - 1]
      const filter = message.kind === 'review' ? 'review' : 'active'
      if (page && page.notice && page.filter) {
        page.filter({ currentTarget: { dataset: { id: filter } } })
        wx.pageScrollTo({ scrollTop: 0, duration: 180 })
      } else {
        const found = stack.findIndex(p => p.notice && p.filter)
        if (found >= 0) {
          stack[found].setData({ filter, rows: [], more: false })
          wx.navigateBack({ delta: stack.length - 1 - found })
        } else wx.navigateTo({ url: '/pages/work/index?filter=' + filter })
      }
    }
  }
})
