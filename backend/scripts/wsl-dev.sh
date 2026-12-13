#!/usr/bin/env bash
# Run in the existing Ubuntu WSL distribution as root. Keep the user's global database and Redis settings unchanged.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
if [ "$(id -u)" != 0 ]; then echo "请用 wsl -u root 运行本脚本" >&2; exit 1; fi
if ! pg_isready -q -h 127.0.0.1 -p 5432; then
  pg_ctlcluster --skip-systemctl-redirect -o '-c listen_addresses=127.0.0.1' 14 main start
fi
admin() { runuser -u postgres -- psql -XqAt -v ON_ERROR_STOP=1 -p 5432 -d postgres "$@"; }
if [ ! -f .env ]; then
  if [ -n "$(admin -c "SELECT rolname FROM pg_roles WHERE rolname='water_delivery'")" ] ||
     [ -n "$(admin -c "SELECT datname FROM pg_database WHERE datname IN ('water_delivery','water_delivery_test')")" ]; then
    echo '已有同名用户或数据库，请从 .env.example 手动配置 backend/.env。' >&2
    exit 1
  fi
  dbpass=$(openssl rand -hex 32)
  redispass=$(openssl rand -hex 32)
  merchant=$(openssl rand -hex 32)
  admin <<SQL
CREATE ROLE water_delivery LOGIN PASSWORD '$dbpass' NOSUPERUSER NOCREATEDB NOCREATEROLE;
CREATE DATABASE water_delivery OWNER water_delivery;
CREATE DATABASE water_delivery_test OWNER water_delivery;
SQL
  ( set -o noclobber
    cat > .env <<ENV
HTTP_ADDR=127.0.0.1:8090
AUTH_MODE=dev
DB_DRIVER=postgres
DB_DSN=postgres://water_delivery:$dbpass@127.0.0.1:5432/water_delivery?sslmode=disable
TEST_DB_DSN=postgres://water_delivery:$dbpass@127.0.0.1:5432/water_delivery_test?sslmode=disable
REDIS_ADDR=127.0.0.1:6387
REDIS_PASSWORD=$redispass
MERCHANT_TOKEN=$merchant
AUTO_MIGRATE=true
SEED_CATALOG=true
ENV
  )
fi

# Dedicated volatile Redis instance for sessions. Never modify or flush a shared server.
pass=$(sed -n 's/^REDIS_PASSWORD=//p' .env | tr -d '\r')
if ! grep -q '^REDIS_ADDR=127\.0\.0\.1:6387' .env || [[ ! "$pass" =~ ^[[:xdigit:]]{64}$ ]]; then
  echo '请按 backend/.env 配置自行启动 Redis。' >&2
  exit 1
fi
ping_redis() { REDISCLI_AUTH="$pass" redis-cli -h 127.0.0.1 -p 6387 ping 2>/dev/null | grep -q PONG; }
if ! ping_redis; then
  install -d -m 0700 -o redis -g redis /run/water-delivery-dev
  runuser -u redis -- redis-server - <<REDIS
bind 127.0.0.1
port 6387
dir /run/water-delivery-dev
pidfile /run/water-delivery-dev/redis.pid
logfile /run/water-delivery-dev/redis.log
daemonize yes
requirepass $pass
save ""
appendonly no
REDIS
  for _ in {1..20}; do ping_redis && break; sleep 0.1; done
  ping_redis || { echo '项目 Redis 启动失败，请检查端口 6387。' >&2; exit 1; }
fi
pg_isready -h 127.0.0.1 -p 5432
echo 'Redis 127.0.0.1:6387 OK'
