// Optional local preview. The WeChat project itself has no build step.
const fs = require('node:fs')
const path = require('node:path')
const { execFileSync } = require('node:child_process')
const { Script } = require('node:vm')
const root = path.resolve(__dirname, '../..')
const source = path.join(root, 'miniprogram')
const output = path.join(root, 'preview')
const ide = path.join(process.env['ProgramFiles(x86)'] || 'C:/Program Files (x86)', 'Tencent/微信web开发者工具')
const directory = process.env.WX_COMPILERS ||
  ['resources/app.asar.unpacked', 'code/package.nw']
    .map(base => path.join(ide, base, 'node_modules/wcc-exec'))
    .find(dir => fs.existsSync(path.join(dir, 'wcc.exe'))) || ide
const files = fs
  .readdirSync(source, { recursive: true })
  .map((f) => f.replaceAll('\\', '/'))
  .sort()
const read = (file) => fs.readFileSync(path.join(source, file), 'utf8')
const app = JSON.parse(read('app.json'))
const templates = files.filter((f) => f.endsWith('.wxml')).map((f) => './' + f)
const stylesheets = files.filter((f) => f.endsWith('.wxss')).map((f) => './' + f)
const scripts = []
const assets = {}

function compile(name, args) {
  const program = path.join(directory, name + (process.platform === 'win32' ? '.exe' : ''))
  if (!fs.existsSync(program))
    throw Error('找不到 ' + program + '，请将 WX_COMPILERS 设为含 wcc 和 wcsc 的目录')
  return execFileSync(program, args, {
    cwd: source,
    encoding: 'utf8',
    windowsHide: true,
    maxBuffer: 8 * 1024 * 1024
  })
}

function stylesheet(route) {
  const main = './' + route + '.wxss'
  // Compile every entry with its imports, exactly once for the respective page.
  return compile('wcsc', ['-lc', main, ...stylesheets.filter((s) => s !== main)])
    .replaceAll('%%HERESUFFIX%%', '')
    .replace(/%%\?(-?[\d.]+rpx)\?%%/g, '$1')
    .replace(/^body\s*\{/gm, '#viewport {')
    .replace(/\bwx-(input|textarea)\b/g, '$1')
}

const views = compile('wcc', templates).replace(/[ \t]+$/gm, '')
const styles = { common: stylesheet('app') }
for (const route of app.pages) {
  JSON.parse(read(route + '.json'))
  styles[route] = stylesheet(route)
}
for (const file of files) {
  if (/\.(png|jpg)$/.test(file)) {
    const type = file.endsWith('.jpg') ? 'jpeg' : 'png'
    const bytes = fs.readFileSync(path.join(source, file))
    assets['/' + file] = 'data:image/' + type + ';base64,' + bytes.toString('base64')
  } else if (file.endsWith('.js') && file !== 'app.js') {
    const key = JSON.stringify(file.slice(0, -3))
    scripts.push(key + ': (module,require,Page)=>{\n' + read(file) + '\n}')
  }
}

const script = [
  'const assets=' + JSON.stringify(assets) + ';',
  'const app=' + JSON.stringify(app) + ';',
  'const modules={' + scripts.join(',\n') + '};',
  'const styles=' + JSON.stringify(styles) + ';',
  views,
  fs.readFileSync(path.join(__dirname, 'runtime.js'), 'utf8')
]
  .join('\n')
  .replace(/<\/script/gi, '<\\/script')
new Script(script, { filename: 'preview/index.html' })

const shell = fs.readFileSync(path.join(__dirname, 'shell.html'), 'utf8')
const html = shell.replace('/*GENERATED*/', () => script)
fs.mkdirSync(output, { recursive: true })
fs.writeFileSync(path.join(output, 'index.html'), html)
console.log('已编译 ' + app.pages.length + ' 个页面 · preview/index.html')
