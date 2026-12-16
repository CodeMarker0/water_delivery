// Build a standalone WeChat DevTools project matching a specific account's
// granted permissions. The ordinary source project keeps the complete UI.
const fs = require('node:fs')
const path = require('node:path')
const root = path.resolve(__dirname, '..')
const read = file => JSON.parse(fs.readFileSync(file, 'utf8'))
const write = (file, object) => fs.writeFileSync(file, JSON.stringify(object, null, 2) + '\n')
const supported = { manual: [], choose: ['chooseLocation'], nearby: ['getFuzzyLocation'], full: ['chooseLocation', 'getFuzzyLocation'] }

function build(mode = 'manual', projectRoot = root, destination = path.join(projectRoot, '.work')) {
  if (!Object.hasOwn(supported, mode)) throw Error('Choose manual, choose, nearby or full')
  const config = read(path.join(projectRoot, 'project.config.json'))
  if (config.miniprogramRoot !== 'miniprogram/' || config.compileType !== 'miniprogram') throw Error('Invalid source root')
  const privateFile = path.join(projectRoot, 'project.private.config.json')
  const registered = fs.existsSync(privateFile) ? read(privateFile) : {}
  if (registered.appid) config.appid = registered.appid
  config.setting.urlCheck = true
  fs.mkdirSync(destination, { recursive: true })
  const project = fs.mkdtempSync(path.join(destination, 'trial-' + mode + '-'))
  const output = path.join(project, 'miniprogram')
  fs.cpSync(path.join(projectRoot, 'miniprogram'), output, { recursive: true,
    filter(source) {
      if (fs.lstatSync(source).isSymbolicLink()) throw Error('No links in release artifacts')
      return !path.basename(source).startsWith('.')
    }
  })
  write(path.join(project, 'project.config.json'), config)
  const appFile = path.join(output, 'app.json')
  const app = read(appFile)
  const enabled = supported[mode]
  if (app.requiredPrivateInfos.some(name => !supported.full.includes(name))) throw Error('Review extra private interfaces')
  if (enabled.length) app.requiredPrivateInfos = enabled
  else delete app.requiredPrivateInfos
  if (!enabled.includes('chooseLocation')) delete app.permission['scope.userLocation']
  if (!Object.keys(app.permission).length) delete app.permission
  write(appFile, app)
  const adapter = path.join(output, 'lib/native-location.js')
  const source = fs.readFileSync(adapter, 'utf8').split('\n').filter(line =>
    supported.full.every(name => enabled.includes(name) || !line.includes('wx.' + name))
  ).join('\n')
  for (const name of supported.full) {
    if (source.includes('wx.' + name) !== enabled.includes(name)) throw Error('Check native location adapter')
  }
  fs.writeFileSync(adapter, source)
  return project
}

if (require.main === module) console.log(build(process.argv[2]))
module.exports = { build }
