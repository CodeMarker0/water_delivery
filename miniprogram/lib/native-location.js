// Optional native location capabilities. Trial builds only include the
// methods that are enabled on the target account (tools/package-trial.cjs).
module.exports = {
  get choose() { return typeof wx.chooseLocation === 'function' && (options => wx.chooseLocation(options)) },
  get nearby() { return typeof wx.getFuzzyLocation === 'function' && (options => wx.getFuzzyLocation(options)) }
}
