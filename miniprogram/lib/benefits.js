const { money } = require('./catalog')
const { pad } = require('./time')

function stamp(ms) {
  const d = new Date(ms + 8 * 3600000)
  return [d.getUTCFullYear(), pad(d.getUTCMonth() + 1), pad(d.getUTCDate())].join('-') +
    ' ' + pad(d.getUTCHours()) + ':' + pad(d.getUTCMinutes())
}

function vouchers(coupons) {
  return coupons.map(c => ({
    ...c, face: money(c.amount), threshold: c.minimum ? '满 ¥' + money(c.minimum) + ' 可用' : '无门槛',
    expiry: stamp(c.expiresAt)
  }))
}

// The server validates the coupon, balance and total in the order transaction.
// Keep cents until rendering, and never let a gift offset the barrel deposit.
function computeBill(bill, account, couponId, useWallet) {
  if (!account) return bill
  const { member, coupons } = account
  const subtotal = Math.round(Number(bill.subtotal) * 100)
  const deposit = Math.round(Number(bill.deposit) * 100)
  const chosen = coupons.find(c => c.id === couponId && c.minimum <= subtotal)
  const discount = chosen ? Math.min(subtotal, chosen.amount) : 0
  const gift = useWallet ? Math.min(member.gift, subtotal - discount) : 0
  const total = subtotal + deposit - discount
  const principal = useWallet ? Math.min(member.principal, total - gift) : 0
  const due = total - principal - gift
  return {
    ...bill, couponId: chosen ? chosen.id : '', discount: money(discount),
    walletPaid: money(principal + gift), walletCents: principal + gift,
    total: money(total), cashDue: money(due), subtotalCents: subtotal,
    method: principal + gift ? (due ? '余额及货到付款' : '余额支付') : (due ? '货到付款' : '无需付款')
  }
}

module.exports = { computeBill, stamp, vouchers }
