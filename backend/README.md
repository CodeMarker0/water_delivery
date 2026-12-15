# 清屿送水后端

服务使用 Go 1.25、Gin、GORM 和 go-redis。默认开发库是 PostgreSQL，MySQL 使用相同的模型和业务代码。Redis 保存限时登录会话、微信接口令牌和短期去重标记等。数据库承担订单去重和状态一致性检查。

## 本机启动

从仓库根目录运行。已有本机配置时无需重新生成密钥。

```powershell
wsl.exe -d Ubuntu-22.04 -u root -- bash backend/scripts/wsl-dev.sh
go run ./backend -c backend/config.dev.yaml
```

脚本需要已安装的 PostgreSQL 14 主集群和 Redis 二进制文件。首次运行会新建普通账号 `water_delivery`、开发库 `water_delivery`、集成测试库 `water_delivery_test`，把随机口令写入 `backend/.env`。同名资源存在且缺少配置时会停止，避免覆盖。PostgreSQL 启动参数只对本次进程生效。项目专用 Redis 监听本机 6387 端口，不会清空其他 Redis 服务。

已有自己的数据库时，可直接复制 [.env.example](.env.example) 为 `backend/.env`，配置连接串、Redis 和水站密钥，跳过 WSL 脚本。服务启动时会检查两项依赖。

## 选择配置

服务使用标准库 `flag` 读取命令行参数，Viper 解析 YAML 和环境变量，godotenv 读取本地凭据。对同一个配置项，优先级从高到低依次为 **命令行、进程环境变量、指定的环境文件、YAML、内置默认值**。

```powershell
# 指定开发配置，临时改端口和日志级别
go run ./backend -c backend/config.dev.yaml -addr 127.0.0.1:8091 -log-level debug

# 兼容旧版启动，从 backend/.env 和进程环境变量读取
go run ./backend

# 生产部署示例，先注入下文列出的生产凭据
go build -o water ./backend
./water -c backend/config.prod.yaml
```

- [开发配置](config.dev.yaml) 读取与 YAML 同目录的 `.env`。可以复制为 `backend/config.local.yaml`，通过 `-c backend/config.local.yaml` 启动。自定义文件中的 `env_file` 相对于 YAML 所在目录解析，设置为空字符串可禁用。未传 `-c` 时不读取 YAML，从仓库根目录启动会查找 `backend/.env`，在后端目录启动则查找 `.env`。
- [生产配置](config.prod.yaml) 使用 `env_file: ""`，默认启用微信登录、关闭自动迁移和样例商品。请提前准备表结构并注入 `DB_DSN`、`REDIS_ADDR`、`REDIS_PASSWORD`、`MERCHANT_TOKEN`、`WECHAT_APP_ID` 和 `WECHAT_APP_SECRET`。数据库、Redis 的连接凭据请按部署环境配置。
- YAML 字符串支持 `${变量名}`。服务会在解析 YAML 后替换占位符，使用到的变量缺失或指定的 YAML 文件不存在时启动失败。本机 `.env`、`config.yaml` 和 `*.local.yaml` 已被 Git 忽略。请勿把凭据写入仓库中的开发或生产模板。
- 完整地址 `HTTP_ADDR`、`REDIS_ADDR` 优先于相应的主机和端口字段。若已设置 `DB_DSN`，会直接使用它。要使用拆分字段，请先去掉现有的完整连接串，再设置 `DB_PASSWORD`。切换数据库时还需同步修改 `DB_DRIVER` 和端口。

| 配置 | 用途 |
| --- | --- |
| `HTTP_ADDR` | 本机默认 `127.0.0.1:8090` |
| `HTTP_HOST`、`HTTP_PORT`、`GIN_MODE` | 对应 `server.host`、`server.port`、`server.mode` |
| `DB_DRIVER`、`DB_DSN` | 使用下文对应的驱动和连接串 |
| `DB_HOST`、`DB_PORT`、`DB_USERNAME`、`DB_PASSWORD`、`DB_NAME`、`DB_SSLMODE` | 对应 `database` 下的 `host`、`port`、`username`、`password`、`dbname`、`sslmode`。最后一项仅用于 PostgreSQL |
| `DB_MAX_OPEN_CONNS`、`DB_MAX_IDLE_CONNS` | 连接池最大连接数、最大空闲数。默认 20 和 5 |
| `REDIS_ADDR`、`REDIS_PASSWORD`、`REDIS_DB` | Redis 主机、口令和逻辑库，开发脚本使用 `127.0.0.1:6387` |
| `REDIS_HOST`、`REDIS_PORT` | 对应 `redis.host`、`redis.port` |
| `LOG_LEVEL`、`LOG_PATH` | 服务日志级别和目录。默认写入标准错误，设置目录后额外写入该目录的 `water.log` |
| `MERCHANT_TOKEN` | 商家管理凭证，建议生成 32 个随机字节并用十六进制表示 |
| `AUTH_MODE` | `dev` 仅接受回环地址监听，`wechat` 需要正式微信凭证，`catalog` 只开放商品与受保护的商家接口 |
| `WECHAT_APP_ID`、`WECHAT_APP_SECRET` | 微信登录配置，仅供服务端读取 |
| `WECHAT_PHONE_ENABLED` | 对应 `wechat.phone_enabled`，默认关闭，仅限微信登录模式。启用前检查[取号条件](../deploy/station.md#会员访问和收货电话) |
| `AUTO_MIGRATE` | 开发环境启用 GORM AutoMigrate，正式运行建议使用经过审查的版本化迁移 |
| `SEED_CATALOG` | 按商品编号补齐 6 条初始数据，保留已有价格和上下架设置 |
| `TEST_DB_DSN`、`TEST_DB_DRIVER` | 独立集成测试库及其驱动，测试库名必须以 `_test` 结尾 |

## 切换数据库

在 `backend/.env` 中仅保留目标数据库的一组配置，准备好对应的数据库和账号，然后重启 Go 服务。连接串使用示例占位符，密码需要按驱动格式填写。

**PostgreSQL**

```dotenv
DB_DRIVER=postgres
DB_DSN=postgres://water_delivery:REPLACE_ME@127.0.0.1:5432/water_delivery?sslmode=disable
```

**MySQL**

```dotenv
DB_DRIVER=mysql
DB_DSN=water_delivery:REPLACE_ME@tcp(127.0.0.1:3306)/water_delivery?charset=utf8mb4&parseTime=true&loc=UTC
```

MySQL 使用支持事务和行锁的 InnoDB。驱动选择集中在 [database.go](internal/storage/database.go)。两种驱动已通过同一组集成测试。更换连接串只改变目标库，**不会迁移商品、用户或历史订单**。若需迁移已有数据，请单独备份、迁移、核对主键与金额并验证自增序列。切库后 Redis 会话隔离，客户端会重新登录。

## 顾客与水站

- 小程序的「我的 → 调试数据源」只在微信开发者工具中显示。选择「本机联调」后由服务端签发随机设备凭证，清空小程序储存会失去该开发身份。演示地址和模拟订单不会上传。工作台授权、充值、发券、接单通知等操作请看[水站说明](../deploy/station.md)。
- [水站接单台](http://127.0.0.1:8090/merchant/) 使用 `MERCHANT_TOKEN`，管理凭证只保存在打开的页面内存，刷新后需要重新输入。不要放进小程序、URL 或源码。接单台每 10 秒刷新一次，小程序对进行中的订单定期刷新。
- 开发模式仅供本机联调。正式接入时，用自己的 AppID 导入项目，将 [api.js](../miniprogram/lib/api.js) 中的 `productionOrigin` 配为小程序的 request 和 downloadFile 合法域名。服务端设为 `AUTH_MODE=wechat`，配置相同的 AppID 和对应 AppSecret。服务端使用登录码换取身份后签发自己的会话，客户端拿不到 AppSecret 和微信会话密钥。
- [Oracle 部署](../deploy/README.md)使用独立配置。在 `catalog` 模式下，商品接口的 `orderingEnabled` 为 false，登录、顾客地址和订单接口统一返回 503 和 `ordering_disabled`。商家接口继续校验管理凭证。
- 网页密钥仅给可信管理员使用，员工通过本人微信会话和服务端角色鉴权。线上充值与微信消息均需另行配置，默认关闭。公开运营前需核对资质和隐私告知、商户对账、访问限速、备份和密钥管理。

## API 速查

服务状态通过 `GET /healthz` 检查。下表路径统一加 `/api/v1` 前缀。顾客请求使用 `Authorization: Bearer <token>`，商家接口使用 `Authorization: Bearer <MERCHANT_TOKEN>`。请求体为 JSON。金额使用人民币分，时间戳为毫秒，预约按上海时间计算。

从体验版 0.2.1 起，小程序发送 `X-Wallet-View: total`。顾客接口返回合计金额，会员余额为 `member.balance`，流水变动为 `amount`，变动后余额为 `balance`，订单抵扣和到付分别为 `extra.walletPaid` 和 `extra.cashDue`。创建充值单时提交 `amount` 和 `credit`，分别确认实付和预计到账金额。服务端核对已配置的套餐。未带此请求头的旧客户端仍使用原有 v1 响应，后台对账和员工授权不受请求头影响。

含押金的订单若可能使用余额支付押金，小程序先请求 `/orders/quote` 获取本单可抵扣金额。提交订单仍须带上确认过的 `expectedTotal` 和 `expectedWallet`。服务在事务中锁定会员、重新计价并保存[扣款分摊和退款依据](../deploy/station.md#结算活动和账目)。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/catalog` | 公开商品、计价规则、服务器时间、时段及 `orderingEnabled` 和 `phoneEnabled` 能力开关 |
| POST | `/session` | 开发首次发送 `{}`，以后发送 `{"deviceKey":"…"}`。微信模式发送 `{"code":"…"}`。成功后记录本次访问 |
| POST | `/visits` | 已有会话回到前台，无需传参，使用服务端时间与当前会员编号，成功返回 204 |
| POST | `/me/phone` | 发送 `{"code":"…"}`，仅接受用户点击同意后取得的一次性取号凭证，成功返回 `{"phone":"…"}`，不会写入地址 |
| DELETE | `/session` | 注销当前会话，默认有效期 7 天 |
| GET / POST | `/addresses` | 地址列表或新增地址。首条自动设为默认 |
| PUT / DELETE | `/addresses/:id` | 仅允许修改或删除自己的地址 |
| GET | `/me` | 当前会员、角色、可用优惠券、活动和能力开关 |
| POST | `/referral` | 在首次下单前关联独立的推荐标识 |
| GET | `/wallet/entries` | 本人余额流水，包含充值、抵扣和取消订单退回 |
| POST / GET | `/wallet/recharges`、`/wallet/recharges/:id` | 按服务端套餐发起微信充值或查询本人充值单 |
| POST | `/pay/notify` | 仅配置微信支付后启用，使用平台签名验签及 API v3 解密 |
| POST | `/orders/quote` | 提交 `items`、`returns`、`slotId` 和可选抵扣信息，返回商品明细与计价 |
| POST | `/orders` | 确认下单，服务端在事务内重新计价 |
| GET | `/orders`、`/orders/:id` | 本人订单列表、订单详情 |
| POST | `/orders/:id/cancel`、`/orders/:id/receive` | 发货前取消、配送后确认收货 |
| GET | `/merchant/orders`、`/merchant/orders/:id` | 水站查询全部顾客的订单 |
| POST | `/merchant/orders/:id/accept` | 接单。预约单进入 `scheduled`，即时单进入 `accepted` |
| POST | `/merchant/orders/:id/dispatch` | 开始配送，状态变为 `delivering` |
| POST | `/merchant/orders/:id/complete`、`/merchant/orders/:id/cancel` | 确认送达、取消未完成订单 |
| POST | `/merchant/orders/:id/assign`、`/merchant/orders/:id/collect` | 按员工编号指派，或确认一笔已送达订单的到付收款 |
| GET / PUT | `/merchant/team` | 读取员工或按 `code`、`name`、`role` 调整授权 |
| GET / PUT | `/merchant/members`、`/merchant/members/:code` | 分页查会员及详情，含注册 `joined`、最近访问 `lastVisit`（0 表示暂无记录）、已结清消费、订单数与余额。按 `expectedRole` 修改角色、备注和下单权限 |
| GET | `/merchant/report?from=YYYY-MM-DD&to=YYYY-MM-DD` | 期间去重访客 `visitors`、下单访客 `orderingVisitors`、每日变化、支付构成、销量与配送表现，最多 93 天 |
| PUT | `/merchant/inventory` | 全店开关，提交布尔值 `enabled`，初始关闭 |
| PUT | `/merchant/inventory/:id` | 盘点提交 `tracked`、`quantity` 与当前 `version`，不限量时省去数量。过期写入返回 409 |
| GET | `/merchant/inventory/:id/history` | 按时间倒序查看盘点、订单扣减和取消返还 |
| POST | `/merchant/product-images` | 上传不超过 5 MB 的图片二进制，获取 `imageKey` 后随商品保存，传空字符串移除 |
| GET / POST | `/merchant/products` | 列出含已下架商品的目录或新增商品 |
| PUT / POST | `/merchant/products/:id`、`/merchant/products/:id/status` | 编辑商品、按 `active` 上下架 |
| GET | `/merchant/summary`、`/merchant/entries`、`/merchant/recharges` | 日期汇总、分类流水、微信充值对账 |
| GET / PUT | `/merchant/offers` | 读取或配置充值加赠、新客与推荐优惠 |
| POST | `/merchant/coupons` | 按会员编号发券，需要 `Idempotency-Key` |

小程序工作台将 `/merchant` 前缀换为 `/staff`，使用个人登录令牌。送水工只可查团队和相关订单、接单、指派尚未分配的自接订单、配送和确认收款。老板可以通过会员详情管理他人，涉及老板权限必须传入匹配的 `confirmCode`，请求和结果都有权限检查。老版 `/staff/team` 接口仍禁止调整老板身份。`POST /staff/subscribe` 记录员工对配置模板的订阅选择。员工身份不能通过订单或登录请求体传入。

默认 `auth.first_user_admin: true`（环境变量 `FIRST_USER_ADMIN`）。注册事务锁定站点设置，仅允许空库第一位用户自动成为老板。已安装的水站不重分配角色。配置 `storage.product_image_dir` 或 `PRODUCT_IMAGE_DIR` 可把商品图片存到独立目录，留空则使用数据库，详见[部署说明](../deploy/README.md#商品图存储)。

商品图还支持[可选的 S3 兼容存储](../deploy/README.md#可选的-s3-兼容对象存储)。`storage.s3.enabled` 默认为 `false`。开启后，`imageStorage` 为 `s3-files`（保留 Nginx 目录）或 `s3`（仅对象存储）。客户端始终通过水站的上传接口发送图片，不接收存储凭据。仅在配置公开图片域名且该图已写入当前桶时，商品响应才会增加 `imageUrl`。上传失败返回错误并保留原商品。历史图片通过 `-sync-product-images push|verify|pull` 显式迁移。

库存管理默认关闭。创建商品时可附带整数 `stock` 作为初始数量。商品编辑接口不覆盖现有库存。后续盘点使用专门的库存接口，版本号取管理商品列表中的 `stockVersion`，省略时按 0 处理。公开商品只有在启用库存管理且该商品受限时才返回 `stock`，数量不足时服务拒绝报价和下单。订单重试、库存扣减、钱包和优惠券更新在同一事务中处理。

报价和下单省略 `returns` 时默认退回全部循环桶，明确填写 0 为不交空桶。使用优惠券传入 `couponId`，抵扣余额传入 `useWallet=true` 并在提交时给出 `expectedWallet`。金额均为分。`expectedTotal` 为扣除优惠券后的订单金额，`extra.cashDue` 为再扣余额后的到付金额。

列表参数为 `state`、`offset` 和 `limit`。可选状态包括 `all`、`active`、`pending`、`accepted`、`scheduled`、`delivering`、`done`、`cancelled`。默认每页 50 条，最多 100 条。

### 新增地址

```json
{"name":"林小满","phone":"13800006218","area":"云栖花园","room":"3 幢 1 单元 602 室","tag":"家","isDefault":true}
```

### 提交订单

`addressId` 取自当前顾客的地址簿，`slotId` 使用商品接口返回的可用时段。即时配送可用时才有 `soon`。下面的两桶水按每桶 1800 分计算，退回一个同款空桶后需付 3000 分押金，合计 6600 分。

```json
{
  "addressId": "替换为地址编号",
  "items": {"island": 2},
  "returns": 1,
  "slotId": "soon",
  "expectedTotal": 6600,
  "note": "送前电话联系"
}
```

提交时添加 `Idempotency-Key` 请求头，使用 16 到 64 位小写英文字母、数字、下划线或短横线。相同顾客以同一标识重试相同内容会得到已创建订单。首次返回 201，重试返回 200。同一标识提交不同内容返回 409。客户端提供的预期金额只用于检测价格变化。订单明细与收货信息在提交时保存快照。

错误返回 `{"code":"…","message":"…"}`。常见状态为 400 参数错误、401 登录失效、404 记录不存在或不可访问、409 时段或订单状态变化、503 依赖服务不可用。

## 测试

```powershell
go test ./...
go vet ./...
node --test tests/*.test.cjs

# 使用开发脚本创建的 PostgreSQL 测试库和 Redis
$env:WATER_INTEGRATION='1'
go test -count=1 -v ./backend/internal/api
```

测试 MySQL 时另设 `TEST_DB_DRIVER=mysql` 和 `TEST_DB_DSN` 指向空的 MySQL 测试库，再运行相同命令。测试会执行建表和补齐样例商品，清理本次创建的测试用户、地址、订单和登录令牌。不要使用业务库。

本机已在 PostgreSQL 14 和临时 MySQL 8.0.46 上验证同一套 API。并发测试同时提交 10 次相同订单，断言只有 1 笔新订单。微信接口测试使用模拟响应。

[GORM 连接配置](https://gorm.io/docs/connecting_to_the_database.html)和[事务](https://gorm.io/docs/transactions.html)用于实现双数据库存储。[go-redis](https://redis.io/docs/latest/develop/clients/go/) 用于会话读写。
