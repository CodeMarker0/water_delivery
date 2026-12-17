# 清屿送水 · 微信小程序与水站服务

顾客在原生微信小程序中选水、预约、使用优惠券、查看余额和分享商品。老板和送水工用本人微信进入工作台，可分别记录接单人和配送人。服务基于 Go、Gin、GORM、PostgreSQL 或 MySQL 和 Redis。

## 水站如何开始使用

1. 新装生产水站默认关闭首位访客自动提权。负责人首次登录后，由服务器管理员[初始化首位老板](deploy/README.md#管理与验证)。已有水站保留原老板和订单。
2. 老板可以在「我的 → 水站工作台 → 会员管理」授权员工。要进入[网页后台](https://water.byterunning.cn/merchant/)，请用老板账号在「水站工作台 → 登录与安全」扫描网页上的二维码，或输入配对码。请核对电脑上显示的操作再确认。
3. 「商品管理」可拍照或上传商品图。「库存管理」可先按商品录入数量，再开启自动扣减。「经营详情」可按日期看访问人数、下单率、结清、销量和配送统计。货到付款订单在送达后需单独确认收款。

**邀请朋友体验**　微信公众平台管理体验资格。朋友获准后需要实际打开新版，微信登录成功就会出现在水站会员名册，无需先填地址或下单。登录不会取得手机号。顾客可以手填收货电话，符合微信条件的水站还可启用[微信填入](deploy/station.md#会员访问和收货电话)。

[水站使用说明、通知与支付配置](deploy/station.md)　·　[接口与权限](backend/README.md)

商品图默认沿用现有存储方式。需要跨服务器存图时，可选用 [S3 兼容对象存储](deploy/README.md#可选的-s3-兼容对象存储)，也可同时保留 Nginx 本地副本。

## 地址与配送

顾客可在新增或编辑地址时「粘贴并识别」姓名、手机号和地址，核对门牌后保存。识别在本机完成。地图优先使用原标点、地址里能确定的城市或区县、水站设置的默认中心。无法推断时先展示搜索入口。「微信地图选点」和「定位到附近」由用户主动点击，需有相应微信权限。

水站默认自动接单，需核实的订单仍须先由老板确认。送水工可在「待配送」认领，老板也可以指派或自送。配送地图按送达时间排列，纯文字地址能匹配区县时以橙色标注估算区域。老板或负责该单的送水工可以核对后补点，再导航。小程序前台和网页后台会检查新任务，离开小程序后的微信推送需要[配置模板和员工订阅](deploy/station.md#新单与派单提醒)。

| 粘贴识别 | 保存标点 | 接单与配送设置 | 配送导航 |
| :---: | :---: | :---: | :---: |
| ![核对识别结果](preview/station/parsed.png) | ![保存配送点](preview/station/pinned.png) | ![老板接单设置](preview/station/dispatch.png) | ![配送任务](preview/station/delivery.png) |

| 选点入口 | 同名区县 | 微信订阅 | 站内提醒预览 |
| :---: | :---: | :---: | :---: |
| ![搜索区域或在附近选点](preview/station/select-area.png) | ![同名地区](preview/station/ambiguous.png) | ![员工订阅](preview/station/reminders.png) | ![模拟新单提醒](preview/station/demo-alert.png) |

以上截图使用模拟器和虚构订单。详见[地图、接单和交接说明](deploy/station.md#接单与配送)。

## 账号和订单保护

同一会员在最近 60 秒内最多创建 10 笔订单，同时最多保留 10 笔未完成订单。顾客按北京时间当天取消超过 10 笔后，当日后续订单先进入「待核实」。超过 24 桶或应付总额超过 ¥1,000 的订单也由老板核实。重试已提交的同一订单不会重复计数。详见[工作台说明](deploy/station.md#登录与订单核实)和[服务端配置](backend/README.md#安全配置)。

| 网页配对和安全记录 | 手机确认 | 待核实订单 | 员工管理 |
| :---: | :---: | :---: | :---: |
| ![登录与安全](preview/station/safe-login.png) | ![网页确认](preview/station/safe-confirm.png) | ![核实订单](preview/station/ops-review.png) | ![停用工作台](preview/station/employee-control.png) |

以上为模拟器中的隔离测试资料。请勿转发真实配对码或替他人确认网页请求。

## 工作台与钱包预览

以下截图来自微信开发者工具。工作台使用隔离测试数据，钱包使用模拟余额与优惠券。截图过程没有真实支付或发券。

「我的」先留好会员编号和余额卡片的位置，返回时保留本次会话的数值并在后台刷新。顾客查看总余额和每笔净变动，水站可在经营流水里核对分摊金额。

| 首次打开，等待余额 | 账户加载完成 | 余额明细 | 优惠券 |
| :---: | :---: | :---: | :---: |
| ![加载中的个人页](preview/station/profile-loading.png) | ![个人页](preview/station/profile.png) | ![钱包收支](preview/station/wallet.png) | ![我的优惠券](preview/station/coupons.png) |

| 老板工作台 | 送水工认领 | 指派配送人 | 商品管理 |
| :---: | :---: | :---: | :---: |
| ![老板工作台](preview/station/boss-panel.png) | ![送水工认领](preview/station/claim.png) | ![选择同事配送](preview/station/assign.png) | ![商品上下架](preview/station/goods.png) |

| 经营变化 | 会员名册 | 会员详情 | 身份授权 |
| :---: | :---: | :---: | :---: |
| ![经营详情](preview/station/report.png) | ![会员管理](preview/station/directory.png) | ![单个会员](preview/station/member.png) | ![核对编号授权](preview/station/role.png) |

| 添加商品图片 | 库存管理 | 盘点与补货 | 顾客端售罄提示 |
| :---: | :---: | :---: | :---: |
| ![上传商品图](preview/station/photo-ready.png) | ![库存开关](preview/station/inventory.png) | ![库存调整](preview/station/count.png) | ![低库存与售罄](preview/station/sold-out.png) |

| 默认等量换桶 | 使用优惠券 | 余额抵扣 | 员工入口 |
| :---: | :---: | :---: | :---: |
| ![两桶默认退两桶](preview/station/exchange.png) | ![选择优惠券](preview/station/coupon-select.png) | ![余额结算](preview/station/use-benefits.png) | ![仅授权成员可见的工作台入口](preview/station/staff-profile.png) |

## 线上联调实测

以下为首版微信开发者工具 iPhone 12/13 模拟器连接 Oracle 服务的截图。使用注册账号完成微信登录，读取订单并验证结算与预约，截图过程没有提交订单。

| 订水首页 | 商品详情 | 确认订单 | 预约配送 |
| :---: | :---: | :---: | :---: |
| [![订水首页](preview/online/home.png)](preview/online/home.png) | [![商品详情](preview/online/product.png)](preview/online/product.png) | [![确认订单](preview/online/checkout.png)](preview/online/checkout.png) | [![预约配送](preview/online/times.png)](preview/online/times.png) |

当前版本按循环桶数量默认等量换桶。两桶 18.9L 山泉水默认退两桶，应付 36 元。若实际只退一桶，手动减为 1，另收一桶押金 30 元，合计 66 元。服务端按水站时区给出可预约时段。

## 线上服务

[水站接单台](https://water.byterunning.cn/merchant/)　·　[商品接口](https://water.byterunning.cn/api/v1/catalog)　·　[服务状态](https://water.byterunning.cn/healthz)　·　[版本发布与回退](deploy/README.md)

线上接单台由老板本人通过小程序确认登录。首页公开加载商品，已开放下单的水站会在后台尝试微信登录，登录失败也能浏览。小程序从 HTTPS 域名加载商品图和封面图，Nginx 直接返回图片，Cloudflare 可以缓存。若图片请求失败，已内置的商品会使用包内图片。

向 `master` 推送或发起合并请求会运行测试。推送 `v主版本.次版本.修订号` 标签会在测试成功后发布 Oracle 后端及图片。微信小程序上传、审核与上架由微信平台单独管理。

## 启动本机联调

需要 Go 1.25 或更新版本、PostgreSQL 或 MySQL、Redis。使用已安装 PostgreSQL 14 和 Redis 的 Ubuntu 22.04 WSL 时，可以从仓库根目录的 PowerShell 启动开发环境。其他环境请先按[配置说明](backend/README.md)准备数据库和密钥。

```powershell
wsl.exe -d Ubuntu-22.04 -u root -- bash backend/scripts/wsl-dev.sh
go run ./backend -c backend/config.dev.yaml
```

启动后可查看[服务状态](http://127.0.0.1:8090/healthz)。`-c` 选择 YAML 配置，环境变量可以覆盖文件中的同名配置项。不传 `-c` 时保留原有的环境变量和 `.env` 启动方式。

1. 在微信开发者工具中打开项目，进入「我的 → 调试数据源 → 本机联调」。首次联调需要添加收货地址。请用测试信息。
2. 打开[水站接单台](http://127.0.0.1:8090/merchant/)，输入本机 `backend/.env` 中的 `MERCHANT_TOKEN`。该文件已被 Git 忽略，请勿分享。
3. 在小程序提交订单，普通订单默认自动接单，在后台指派配送人或选择「老板自送」。手动模式需先点「接单」。可在小程序确认收货。已送达且尚未收款的订单会进入「待收款」。

[后端配置、接口与数据库切换](backend/README.md)　·　[查看接单台截图](preview/merchant.png)

## 先看界面

[打开离线交互预览](preview/index.html)　·　[高清下单流程](preview/overview.png)　·　[高清弹层与订单页](preview/interactions.png)

微信开发者工具实测截图可查看[下单与配送](preview/wechat.png)和[商品详情、预约与订单列表](preview/wechat-interactions.png)。截图来自官方 iPhone 12/13 Pro 模拟器，微信基础库为 3.15.3。

![从选水、结算到配送进度](preview/overview.png)

## 在微信开发者工具中查看

1. 打开微信开发者工具，选择「小程序」并导入包含 `project.config.json` 的项目根目录。
2. 仓库默认使用 `touristappid`。开发者可在项目根目录的 `project.private.config.json` 配置自己的 `appid`。该文件已被 Git 忽略。线上登录需要与服务端同一微信小程序的 AppID，AppSecret 只放在服务器。
3. 点击「编译」进入订水首页。项目使用原生 WXML、WXSS、JavaScript 和微信 tabBar，运行小程序无需构建 npm 包或启动服务器。

如只想先试界面，双击 `preview/index.html`。首页有多张宣传图时每 5 秒自动切换，可左右滑动或点击圆点选图。打开商品详情、购物袋或离开首页时暂停轮播。电脑上也可用鼠标拖动图片，下拉弹层标题区即可收起。预览使用小程序编译后的视图和本地逻辑，单独模拟微信胶囊、导航、存储和弹窗。字体、键盘、手势与安全区请以实际微信环境为准。预览文件与截图位于小程序代码目录之外。

## 离线体验路径

- **直接订水**　点首页「立即订购」，把清屿 18.9L 改成 2 桶，退回 1 个空桶。商品 36 元，加 1 个桶的押金 30 元，合计 66 元。
- **合并下单**　点击不同商品的加号，点底部购物袋可调整数量。直接购买和历史复购会保留已有购物袋。
- **预约与地址**　从地址栏进入地址簿，选择或编辑地址。确认页可改配送时间、填写备注。试用时请填写虚构信息。
- **查看订单**　提交后查看配送进度。尽快送达的演示订单约 20 秒进入「配送中」，可确认收货。预约单在预约时段前显示「已预约」。历史订单可以再次购买。
- **管理信息**　「我的」页面集中展示地址、配送规则和退桶说明。

## 设计与数据

首页先显示配送地址和可送达时间，商品信息按名称、容量、价格排列。操作区沿用微信胶囊的实际位置和底部安全区。布局参考 [Apple 人机界面指南](https://developer.apple.com/design/human-interface-guidelines/layout)，用字号、留白和少量分隔线区分层级。

| 文件 | 作用 |
| --- | --- |
| `miniprogram/pages/` | 订水、搜索、确认订单、收货地址、编辑地址、订单列表、订单详情、我的 |
| `miniprogram/ui/` | 共用导航、商品行、数量控件、购物袋、账单样式 |
| `miniprogram/lib/catalog.js` | 六种样例商品、价格、首页推荐与金额计算 |
| `miniprogram/lib/rules.js` | 营业时段、备货时间、押金、限购与演示接单延时 |
| `miniprogram/lib/api.js`、`remote.js` | 登录、网络请求、服务端数据转换与重试 |
| `miniprogram/lib/store.js` | 购物袋、本地演示数据和联调缓存 |
| `backend/internal/` | Gin 路由、商家页面、用户会话、订单逻辑和 GORM 模型 |
| `miniprogram/assets/` | 本地图标、商品图和封面图，详见[图片来源与生成提示词](design/imagery.md) |

**数据源**　开发者工具可选择离线体验、本机联调或线上水站。游客号默认离线，注册小程序及真机默认使用 HTTPS 服务。切换时会隔离购物袋，不会上传原有演示地址和订单。线上水站会写入真实数据库，请勿提交演示订单。品牌、包装、价格与押金规则仍为样例，上架前需核实。真实充值、优惠活动和库存管理默认关闭。电子围栏和充值原路退款尚未实现。

## 验证与重新生成预览

项目有 20 个原生页面，包含地图标点、配送地图、接单设置、钱包、工作台、会员、库存、商品、经营详情和流水管理。离线预览主要展示顾客体验。员工权限、正式登录、地图、分享和支付相关功能需在微信环境中连接服务端。

使用 Node.js 20 或更新版本，在项目根目录运行下列命令。

```powershell
node --test tests/*.test.cjs
node tools/preview/build.cjs
go test ./...
```

第一条运行小程序逻辑与页面检查。第二条调用微信开发者工具自带的 `wcc` 和 `wcsc`，从当前源码重新生成单文件交互预览。若安装路径不同，可先设置 `WX_COMPILERS` 环境变量，指向这两个可执行文件所在的目录。此步骤无需启用开发者工具的服务端口。PNG 截图不随编译自动更新。第三条运行 Go 单元测试，真实数据库测试见[后端测试说明](backend/README.md#测试)。
