const assert = require('node:assert/strict')
const test = require('node:test')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { build } = require('../tools/package-trial.cjs')

test('release packages contain exactly the location APIs that WeChat approved', t => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'water-release-test-'))
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }))
  const root = path.resolve(__dirname, '..')
  for (const [mode, expected] of Object.entries({
    manual: [], choose: ['chooseLocation'], nearby: ['getFuzzyLocation'], full: ['chooseLocation','getFuzzyLocation']
  })) {
    const project = build(mode, root, tmp)
    assert.equal(path.dirname(project), tmp)
    const src = path.join(project, 'miniprogram')
    const cfg = JSON.parse(fs.readFileSync(path.join(src, 'app.json'), 'utf8'))
    const projectCfg = JSON.parse(fs.readFileSync(path.join(project, 'project.config.json'), 'utf8'))
    assert.equal(projectCfg.setting.urlCheck, true)
    assert.equal(fs.existsSync(path.join(project, 'project.private.config.json')), false)
    assert.deepEqual(cfg.requiredPrivateInfos || [], expected)
    assert.equal(!!cfg.permission?.['scope.userLocation'], expected.includes('chooseLocation'))
    const files = fs.readdirSync(src, { recursive: true })
    for (const file of files.filter(f => f.endsWith('.js'))) {
      const data = fs.readFileSync(path.join(src, file), 'utf8')
      for (const name of ['chooseLocation', 'getFuzzyLocation', 'getLocation']) {
        if (!expected.includes(name)) assert.equal(data.includes('wx.' + name), false, file)
      }
    }
    global.wx = { chooseLocation() {}, getFuzzyLocation() {} }
    const native = require(path.join(src, 'lib/native-location.js'))
    assert.equal(!!native.choose, expected.includes('chooseLocation'))
    assert.equal(!!native.nearby, expected.includes('getFuzzyLocation'))
    assert.ok(cfg.pages.includes('pages/route/index') && cfg.pages.includes('pages/work/index'))
    assert.ok(files.includes(path.join('lib','places-data.js')))
  }
  assert.throws(() => build('unrecognized', root, tmp))
})
