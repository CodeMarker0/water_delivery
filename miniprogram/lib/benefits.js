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

function paidBill(bill, paid) {
  const due = bill.totalCents - paid
  return {
    ...bill, needsQuote: false, walletPaid: money(paid), walletCents: paid, cashDue: money(due),
    method: paid ? (due ? '余额及货到付款' : '余额支付') : (due ? '货到付款' : '无需付款')
  }
}

// Only the server knows how much of a refundable deposit the balance can cover.
// Regular exchanges are calculated locally and rechecked in the order transaction.
function computeBill(bill, account, couponId, useWallet) {
  if (!account) return bill
  const { member, coupons } = account
  const subtotal = Math.round(Number(bill.subtotal) * 100)
  const deposit = Math.round(Number(bill.deposit) * 100)
  const chosen = coupons.find(c => c.id === couponId && c.minimum <= subtotal)
  const discount = chosen ? Math.min(subtotal, chosen.amount) : 0
  const total = subtotal + deposit - discount
  const next = {
    ...bill, couponId: chosen ? chosen.id : '', discount: money(discount),
    total: money(total), totalCents: total, subtotalCents: subtotal
  }
  const paid = useWallet ? Math.min(total, member.balance) : 0
  if (paid > subtotal - discount) {
    return { ...next, needsQuote: true, walletPaid: '—', cashDue: '—', method: '待确认' }
  }
  return paidBill(next, paid)
}

function applyQuote(bill, quote, balance) {
  const { walletPaid, cashDue } = quote.extra || {}
  if (!Number.isSafeInteger(walletPaid) || walletPaid < 0 || walletPaid > Math.min(balance, bill.totalCents) ||
      quote.total !== bill.totalCents || quote.subtotal !== bill.subtotalCents || quote.returns !== bill.returns ||
      quote.total - walletPaid !== cashDue || money(quote.extra.discount) !== bill.discount) {
    throw new Error('金额已变化，请重新确认')
  }
  return { ...paidBill(bill, walletPaid), depositLimited: walletPaid < Math.min(balance, bill.totalCents) }
}

module.exports = { computeBill, applyQuote, stamp, vouchers }
