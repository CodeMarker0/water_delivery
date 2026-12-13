// Only the sheet header handles downward drags. Lists inside the sheet scroll normally.
module.exports = {
  showSheet(sheet, extra = {}) {
    if (this.data.hasTab) wx.hideTabBar({ animation: false })
    this.setData({ sheet, sheetStyle: '', ...extra })
  },
  closeSheet() {
    clearTimeout(this.dismissTimer)
    this.drag = null
    if (this.data.hasTab) wx.showTabBar({ animation: false })
    this.setData({ sheet: '', sheetStyle: '' })
  },
  dismiss() {
    clearTimeout(this.dismissTimer)
    this.setData({ sheetStyle: 'transform:translateY(100%)' })
    this.dismissTimer = setTimeout(() => this.closeSheet(), 175)
  },
  startDrag(event) {
    this.drag = { y: event.touches[0].clientY, at: Date.now(), offset: 0 }
  },
  moveDrag(event) {
    if (!this.drag || !event.touches.length) return
    const distance = Math.max(0, Math.round(event.touches[0].clientY - this.drag.y))
    if (Math.abs(distance - this.drag.offset) < 3) return
    this.drag.offset = distance
    this.setData({ sheetStyle: 'transition:none;transform:translateY(' + distance + 'px)' })
  },
  endDrag() {
    if (!this.drag) return
    const { offset, at } = this.drag
    this.drag = null
    const flick = offset > 22 && Date.now() - at < 180
    if (offset > 74 || flick) this.dismiss()
    else this.setData({ sheetStyle: '' })
  },
  cancelDrag() {
    this.drag = null
    this.setData({ sheetStyle: '' })
  }
}
