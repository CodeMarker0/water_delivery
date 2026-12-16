function normalized(form) {
  return {
    name: form.name.trim(), phone: form.phone.trim(), area: form.area.trim().replace(/\s+/g, ' '),
    room: form.room.trim().replace(/\s+/g, ' '), tag: form.tag,
    ...(form.location ? { location: form.location } : {})
  }
}

function validationError(address) {
  if (!address.name) return '请填写收货人'
  if (!/^1[3-9]\d{9}$/.test(address.phone)) return '请填写正确的手机号'
  if (!address.area) return '请填写小区或大厦名称'
  if (!address.room) return '请填写楼栋和门牌号'
  if (address.name.length > 15 || address.area.length > 40 || address.room.length > 60) return '请缩短过长的收货信息'
  return ''
}

module.exports = { normalized, validationError }
