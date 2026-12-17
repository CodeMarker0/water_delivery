# 清屿送水

面向社区水站的原生微信小程序。顾客预约送水到家，送水工在手机上接单配送，老板通过小程序和[网页后台](https://water.byterunning.cn/merchant/)管理水站。

[水站使用指南](deploy/station.md) · [后端配置与 API](backend/README.md) · [部署与回滚](deploy/README.md)

| 选水 | 确认订单 | 水站工作台 | 经营详情 |
| :---: | :---: | :---: | :---: |
| ![首页选水](preview/online/home.png) | ![等量换桶和余额抵扣](preview/station/exchange.png) | ![接单与新单提醒](preview/station/reminders.png) | ![经营趋势](preview/station/report.png) |

## 现有功能

- **顾客**可粘贴地址自动填表、在地图选点、预约配送或再次购买。订购循环桶装水时，默认退回同等数量的空桶，可手动调整。
- **送水工**可认领订单、补充配送点、导航和确认收款。水站默认自动接单，接单人和配送人分别记录。
- **老板**可指派或亲自配送，管理商品、库存和员工权限，配置优惠活动，查看经营数据并导出流水。

**结算**时可先用券，再用余额，余款到付。取消未结清订单会退回已扣余额并恢复原券。[微信充值](deploy/station.md#微信支付接入)已实现回调验签、查单和入账，默认关闭。启用前需配置商户信息和充值金额，并完成真机验证。

**新单提醒**可在小程序和网页后台查看。若要在退出小程序后收到[微信服务通知](deploy/station.md#新单与派单提醒)，老板和送水工需各自在「我的 → 水站工作台」点「订阅一次」。每次授权可收一条提醒，派单只通知指定配送人。

## 待开发

### 支付与退款

- [ ] 在独立测试环境提供模拟收银台，覆盖充值、订单支付、取消、失败、退款和重复回调。
- [ ] 支持下单时直接用微信支付。
- [ ] 支持组合支付，余额不足时用微信支付补差价。
- [ ] 允许老板开启或关闭货到付款。
- [ ] 支持微信充值和订单原路退款，组合支付按原渠道分别退回。

### 员工通知

- [ ] 让员工在接单或确认送达时选择是否订阅下一条提醒。
- [ ] 评估通过企业微信向在岗员工持续发送新单和派单通知。

## 本地运行

下载仓库后，双击 `preview/index.html` 即可离线体验顾客端。用微信开发者工具导入含 `project.config.json` 的仓库根目录，可运行原生小程序。游客号默认使用离线数据。

后端使用 Go 1.25+、Gin、GORM 和 Redis，支持 PostgreSQL 和 MySQL。若 WSL 的 Ubuntu 22.04 已安装 PostgreSQL 14 和 Redis，可在仓库根目录用 PowerShell 启动。其他环境见[后端启动说明](backend/README.md#本机启动)。

```powershell
wsl.exe -d Ubuntu-22.04 -u root -- bash backend/scripts/wsl-dev.sh
go run ./backend -c backend/config.dev.yaml
```

1. 在开发者工具中选择「我的 → 调试数据源 → 本机联调」。使用正式 AppID 或真机时默认连接线上水站，**请勿在线上提交测试订单**。
2. 打开[本机管理后台](http://127.0.0.1:8090/merchant/)，使用 `backend/.env` 中的 `MERCHANT_TOKEN` 登录。生产环境需先[绑定首位老板](deploy/README.md#管理与验证)，再由老板在小程序中确认登录。

## 测试与发布

```sh
node --test tests/*.test.cjs
go test ./...
```

[集成测试](backend/README.md#测试)另需独立测试库和 Redis，可模拟微信支付回调和消息投递。更新页面后，在装有微信开发者工具的 Windows 环境中运行 `node tools/preview/build.cjs` 可重新生成离线预览。

推送到 `master` 或发起合并请求会运行测试。推送 `vX.Y.Z` 标签会触发[后端发布](deploy/README.md#发布)，微信小程序需[单独打包](deploy/station.md#按微信已开通的接口打包)和上传。
