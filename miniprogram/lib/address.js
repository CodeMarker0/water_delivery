function normalized(form) {
  return {
    name: form.name.trim(), phone: form.phone.trim(), area: form.area.trim(),
    room: form.room.trim(), tag: form.tag
  }
}

function validationError(address) {
  if (!address.name) return '请填写收货人'
  if (!/^1[3-9]\d{9}$/.test(address.phone)) return '请填写正确的手机号'
  if (!address.area) return '请填写小区或大厦名称'
  if (!address.room) return '请填写楼栋和门牌号'
  return ''
}

module.exports = { normalized, validationError }
