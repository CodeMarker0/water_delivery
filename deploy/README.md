# 清屿送水的 Oracle 部署

[线上健康检查](https://water.byterunning.cn/healthz)　·　[商品目录](https://water.byterunning.cn/api/v1/catalog)　·　[接单台](https://water.byterunning.cn/merchant/)　·　[GitHub Actions](https://github.com/CodeMarker0/water_delivery/actions)

## 服务边界

| 资源 | 位置与权限 |
| --- | --- |
| Go 服务 | `water-delivery.service`，以无登录权限的 `water-delivery` 身份运行，监听 `127.0.0.1:9128` |
| 生产配置 | `/etc/water-delivery/config.yaml` 配合 systemd 的 `server.env` 及可选 `wechat.env`，密钥文件仅 root 可读 |
| PostgreSQL | 复用本机 5432 实例，单独的 `water_delivery` 库和普通登录角色 |
| Redis | 复用本机 6379 实例，使用逻辑库 5 和 `water:v1:` 会话前缀。逻辑库不能替代独立 ACL |
| 发布目录 | `/srv/water-delivery/app/releases/`，`current` 指向当前版本。正常发布保留最近五个版本 |
| 静态目录 | `/srv/water-delivery/app/assets/<图片摘要>/{products,covers}/`，Nginx 仅允许指定路径的 JPEG，拒绝符号链接 |
| 上传的商品图 | `/srv/water-delivery/media/products/<SHA-256>.jpg`，与版本目录分离，供 Nginx 读取 |
| 入口 | `/etc/nginx/conf.d/water.conf`，HTTPS 复用现有 Cloudflare 源站证书。接口与接单台禁止缓存，图片可缓存一年 |

修改 `miniprogram/assets/products/<商品编号>.jpg` 或 `miniprogram/assets/covers/<标识>.jpg`，随下一个版本发布。商品接口返回 `assetVersion`，客户端按 `/assets/<assetVersion>/products/island.jpg` 规则拼接地址。图片内容或文件名变更都会改变版本。程序升级保留旧图片，便于旧链接和回退使用。长期运行后可按引用和缓存期限单独清理。客户文件、凭据及上传凭证不能放入这个目录。

## 商品图存储

小程序与网页后台都支持老板直接上传商品图。Go 只在写入时验证和处理图片。Oracle 的 `water-delivery.service` 仅在 `/srv/water-delivery/media/products` 获得额外写权限。Nginx 单独为两个授权上传接口设置 5 MB 请求上限，其他接口继续使用 24 KB 上限。读取 `/api/v1/product-images/<SHA-256>.jpg` 时由 Nginx 直接返回，响应标记为 `X-Water-Assets: nginx`，可按内容摘要缓存。

从 0.2 的标准 Oracle 部署升级时，将 `oracle/enable-media.sh`、`oracle/water.conf` 和 `oracle/water-delivery.service` 放在同一受信目录，核对后执行 `sudo bash enable-media.sh`。脚本会核对当前配置、备份旧文件并验证 Nginx，再重载 Nginx 和 systemd 配置。下次正常发布或重启水站服务时生效。若站点已有自定义配置，手工合并对应目录、上传和静态资源设置。

没有可写目录时，可将 `storage.product_image_dir` 留空。服务以数据库保存已处理的图片，客户端通过 20 KB 分片上传。未完成的片段按登录会话隔离，10 分钟后从 Redis 过期。之后启用目录，服务启动时会把仍有关联的图片同步到磁盘并保留旧的数据库图片地址。备份时应包含数据库和媒体目录。回退程序前需确认旧版本仍能执行库存扣减和返还。

### 可选的 S3 兼容对象存储

默认关闭。使用现有 Oracle 部署时可以继续保留磁盘副本和 Nginx 静态路径，开启后每张新图会先写入对象存储。原始相机文件不会上传到桶，服务只保存处理后的 JPEG。对象键由前缀和图片内容摘要组成。请备份业务数据库中的图片引用和对象索引。

| 配置 | 新图片的保存与访问 |
| --- | --- |
| 关闭 S3，保留图片目录 | 写入本机目录，Nginx 提供原有地址 |
| 关闭 S3，图片目录为空 | 数据库存图，通过 `/api/v1/catalog-images/` 读取 |
| 开启 S3，保留图片目录 | 写入桶并保留磁盘副本。默认走 `/api/v1/product-images/`，Nginx 可直接响应 |
| 开启 S3，图片目录为空 | 只把图片内容写入桶，客户端通过同域 `/api/v1/object-images/` 读取。服务器签名下载并核对摘要 |

接入前先创建专用桶，给服务账号授予目标前缀内的读写权限。程序不会创建桶、列举全桶、删除对象或改变公开访问策略。请把以下配置写在服务端，密钥由未纳入 Git 的环境文件提供。Oracle 可以使用 systemd 加载的 `/etc/water-delivery/server.env`。以下是 [Cloudflare R2 的 S3 接口](https://developers.cloudflare.com/r2/api/s3/api/)示例，请替换账号、桶和密钥。

```dotenv
PRODUCT_S3_ENABLED=true
PRODUCT_S3_ENDPOINT=https://<account-id>.r2.cloudflarestorage.com
PRODUCT_S3_REGION=auto
PRODUCT_S3_BUCKET=water-images
PRODUCT_S3_PREFIX=products
PRODUCT_S3_PATH_STYLE=true
PRODUCT_S3_ACCESS_KEY_ID=<access-key-id>
PRODUCT_S3_SECRET_ACCESS_KEY=<secret-access-key>
PRODUCT_S3_PUBLIC_BASE_URL=
```

服务重启后生效。YAML 也可在 `storage.s3` 下设置对应的小写配置项，参见 [配置示例](../backend/config.prod.yaml)。`endpoint` 填服务的 HTTPS 地址，不要带桶名、路径或签名参数。本机模拟器可使用回环 HTTP。其他 S3 服务需按提供商设置区域和寻址方式。默认按路径寻址，虚拟主机寻址可设 `path_style: false`。

默认使用私有桶。若已给公开商品图配置[独立的 HTTPS 图片域名](https://developers.cloudflare.com/r2/buckets/public-buckets/)，可将 `PRODUCT_S3_PUBLIC_BASE_URL` 设为桶根地址，例如 `https://images.example.com`。服务会自动追加前缀和文件名。请在小程序正式环境核对图片域名后再启用。已上传的图片可以直连该域名，加载失败会回到水站原地址。不要填入私有服务端点、带令牌的 URL 或重复的商品图前缀。

#### 迁移与回退

开启 S3 不会批量发送历史图片。需要迁移时，在具有上述配置和目录权限的服务环境内执行下列命令。命令与常规服务使用相同的 `-c` 和环境变量，执行完即退出。仅处理商品当前引用的上传图片，包括已下架商品。随版本发布的内置图片照常由静态目录提供。

```sh
./water -c /etc/water-delivery/config.yaml -sync-product-images push
./water -c /etc/water-delivery/config.yaml -sync-product-images verify
```

建议在原图仍可读取时执行 `push`，随后运行 `verify` 检查远端内容。切换桶、端点或前缀前，先从原配置执行 `pull`。它会将图片恢复到配置的图片目录，目录为空时恢复到数据库。确认成功后再更换目标执行 `push`，或关闭 S3。中途失败可重新运行，过程不会删除原图片。更换密钥或 CDN 域名无需重新上传。

```sh
./water -c /etc/water-delivery/config.yaml -sync-product-images pull
```

如果使用只读系统服务，操作时仍应以服务用户身份读取配置和访问图片目录。原有服务的环境文件可能只对 root 可见，请通过受信任的服务管理器注入环境变量，避免把密钥写进命令行和日志。

## 发布

推送到 `master` 或创建拉取请求会触发 [CI](../.github/workflows/ci.yml)。测试使用临时 PostgreSQL 16、MySQL 8.4、Redis 7，包含竞态检测、页面逻辑、ARM64 编译和发布回退测试。PR 流程不使用生产凭据。

[发布工作流](../.github/workflows/deploy.yml)接收 `vX.Y.Z` 格式的标签，要求提交已合入 `master`。先推送主分支，再用未使用的新版本号打标签。例如发布下一个补丁版本时运行以下命令。

```sh
git push origin master
git tag v0.1.1
git push origin v0.1.1
```

GitHub 的 `production` 环境仅允许标签规则 `v*.*.*`，配置以下三个环境 Secrets。不要将生产凭据加入 PR 工作流。

| Secret | 内容 |
| --- | --- |
| `WATER_SSH_HOST` | Oracle SSH 主机，端口 22，不能使用网页代理域名代替 |
| `WATER_SSH_HOST_KEY` | 从已验证的服务器取得的 SSH 主机公钥，格式为 `ssh-ed25519 <公钥>` |
| `WATER_SSH_KEY` | 专用的 Ed25519 发布私钥，保留 OpenSSH 文件换行 |

SSH 发布账号为 `water-publish`。服务器端 `restrict` 和强制命令只接受 `publish <40 位提交号> <64 位文件摘要>`，从标准输入接收压缩包，不提供终端或端口转发。它的 sudo 权限仅限重启送水服务。具备发布权限的人仍然可以更改服务程序，应严格控制仓库写权限、标签创建和工作流变更。

[打包脚本](package.py)只打包 Go 可执行文件和两类图片。服务器校验摘要、体积、路径、文件格式，切换链接后检查健康状态、提交号和图片版本。启动失败会尝试恢复上个程序版本。GitHub 最后通过公网检查 Cloudflare、商家鉴权与图片内容。外部网络检查失败需要单独排查，流水线会标红。

## 首次安装

脚本针对现有的 Ubuntu ARM64 主机。安装前确认域名到达该源站，Nginx、通配符源站证书、本机 PostgreSQL、Redis 和系统 Python 3 已就绪。需要登录用户可通过 sudo 完成一次初始化。安装脚本遇到同名未托管资源会停止。不会修改其他项目的 systemd 单元、数据库、密钥与发布目录。

在干净的 Linux 或 WSL 工作区执行以下命令，`actions.pub` 须是新项目专属公钥，注释为 `water-delivery-actions`。只传公钥，不传私钥。

```sh
rev=$(git rev-parse HEAD)
stage=$(mktemp -d)
cp deploy/oracle/* deploy/release.py "$stage/"
cp /path/to/water-actions.pub "$stage/actions.pub"
python3 -B deploy/package.py "$rev" "$stage/release.zip"
digest=$(sha256sum "$stage/release.zip" | cut -d' ' -f1)
remote=$(ssh oracle 'umask 077 && mktemp -d')
scp "$stage"/* "oracle:$remote/"
ssh -t oracle "cd '$remote' && sudo bash ./install.sh '$rev' '$digest'"
```

首次启动临时开启自动建表与商品初始化，后续发布关闭。需要变更表结构时，应先备份并运行经过审查的兼容迁移。程序回退不会还原数据库。脚本与 systemd、Nginx 模板只在管理员主动安装时更新，普通发版无法替换这些文件。

## 管理与验证

微信模式使用老板本人扫码确认，旧的共享网页密钥不能登录。已设置老板的水站无需重新绑定。入口和操作步骤见[登录与订单核实](station.md#登录与订单核实)。

新装服务先完成下面的微信配置，在小程序中由负责人登录一次，核对「我的」中的 12 位会员编号。仅在尚未设置任何老板时，由服务器管理员在可信终端运行以下一次性命令，按提示从标准输入填写编号。该命令不会启动新 HTTP 服务。已有老板时会拒绝操作。

```sh
sudo systemd-run --quiet --collect --pipe --wait --uid=water-delivery \
  --property=EnvironmentFile=/etc/water-delivery/server.env \
  --property=EnvironmentFile=/etc/water-delivery/wechat.env \
  /srv/water-delivery/app/current/water -c /etc/water-delivery/config.yaml -init-owner
```

从 0.4.0 升级的 Oracle 站点将 `deploy/oracle/water.conf` 与 `deploy/oracle/enable-security.sh` 一起上传至私有暂存目录，核对摘要后在该目录执行 `sudo bash ./enable-security.sh`。脚本检查原配置、备份、执行 `nginx -t`，只更新送水站点和服务代理设置。随下次服务启动读取本机代理设置和禁用首次自动授权的默认值。原配置若有自定义改动，先合并再验证。

站点访问日志只保留时间、请求编号、方法、路由分类、状态、响应字节和耗时。历史日志和 Cloudflare 的日志策略另行管理。Nginx 只从 [Cloudflare 列出的来源网段](https://www.cloudflare.com/ips/)接受访客地址，维护时核对网段变化。动态服务按来源控制请求速率，微信支付通知不使用同一访客配额。数据库配置、媒体和其他站点不由此脚本修改。

默认 `catalog` 模式允许浏览商品，关闭顾客登录和下单。配置微信时，在小程序后台将 request 和 downloadFile 合法域名设为 `https://water.byterunning.cn`。在服务器使用 `sudoedit /etc/water-delivery/wechat.env` 填写以下变量，保持 root 所有且权限为 0600。AppSecret 不能写入前端、仓库或工作流。

```dotenv
WECHAT_APP_ID=REPLACE_WITH_APP_ID
WECHAT_APP_SECRET=REPLACE_WITH_SERVER_SECRET
AUTH_MODE=wechat
```

执行 `sudo systemctl restart water-delivery` 后检查 `/healthz` 与 `/api/v1/catalog`，确认 `orderingEnabled` 符合预期。需要临时关闭顾客入口时，设为 `AUTH_MODE=catalog` 并重启。该模式也会关闭网页管理登录，请提前处理在途订单。正式上架还需根据水站主体、商品与实际经营范围核对服务类目、备案、隐私指引及审核状态。

```sh
ssh oracle 'systemctl is-active water-delivery nginx postgresql redis-server'
ssh oracle 'readlink /srv/water-delivery/app/current'
python3 -B deploy/smoke.py "$(git rev-list -n 1 v0.1.0)"
```

校验时应使用实际部署的标签，并从对应版本的工作区运行，以便对比图片。手工回退可从已验证的旧提交创建新的版本标签，复用相同流程重新构建。操作前应确认该提交兼容当前数据库。若源站健康而公网不可达，先检查 DNS、Cloudflare 与 Nginx 虚拟主机，避免反复重启其他服务。
