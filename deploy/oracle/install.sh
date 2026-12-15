#!/usr/bin/env bash
# One-time setup on the Ubuntu ARM64 host. Run from a verified private staging
# directory containing these templates, release.py, actions.pub and release.zip.
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
cd "$(dirname "$(readlink -f "$0")")"
fail() { echo "Install stopped: $1" >&2; exit 1; }
[[ $EUID == 0 && $# == 2 && $1 =~ ^[0-9a-f]{40}$ && $2 =~ ^[0-9a-f]{64}$ ]] ||
    fail "use sudo bash install.sh COMMIT SHA256"
[[ $(uname -m) == aarch64 ]] || fail "ARM64 required"
[[ $(sha256sum release.zip | cut -d' ' -f1) == "$2" ]] || fail "archive checksum"
operator=$SUDO_USER
[[ $operator != root && $operator =~ ^[a-z_][a-z0-9_-]*$ ]] || fail "run from your operator account"
home=$(getent passwd "$operator" | cut -d: -f6)
[[ -d $home ]] || fail "operator home"
for cmd in python3 ssh-keygen openssl nginx psql redis-cli systemctl visudo runuser sudo; do
    command -v "$cmd" >/dev/null || fail "missing $cmd"
done
[[ -s /etc/nginx/ssl/cloudflare.crt && -s /etc/nginx/ssl/cloudflare.key ]] || fail "origin TLS"
openssl x509 -in /etc/nginx/ssl/cloudflare.crt -noout -checkhost water.byterunning.cn |
    grep -q 'does match' || fail "TLS certificate name"
openssl x509 -in /etc/nginx/ssl/cloudflare.crt -noout -checkend 0 >/dev/null || fail "expired certificate"
nginx -t
visudo -cqf water-publish.sudoers
ssh-keygen -l -f actions.pub >/dev/null
pub=$(tr -d '\r' < actions.pub)
[[ $pub =~ ^ssh-ed25519\ [a-zA-Z0-9+/=]+\ water-delivery-actions$ ]] || fail "invalid release key"
[[ $(redis-cli -h 127.0.0.1 -n 5 ping) == PONG ]] || fail "Redis DB 5 unavailable"
psql_admin() { (cd / && runuser -u postgres -- psql -XqAt -p 5432 -d postgres -v ON_ERROR_STOP=1 "$@"); }
conf=/etc/water-delivery
app=/srv/water-delivery/app
site=/etc/nginx/conf.d/water.conf
publisher=/var/lib/water-publish
exec 8>/run/water-delivery-install.lock
flock -n 8 || fail "another setup is running"
if [[ ! -f $conf/.managed ]]; then
    for path in "$site" "$conf" "$publisher" /srv/water-delivery /usr/local/libexec/water-release \
            /etc/systemd/system/water-delivery.service /etc/sudoers.d/water-delivery; do
        [[ ! -e $path && ! -L $path ]] || fail "unmanaged $path already exists"
    done
    for user in water-delivery water-publish; do
        if getent passwd "$user" >/dev/null || getent group "$user" >/dev/null; then
            fail "unmanaged user or group $user"
        fi
    done
    [[ -z $(ss -ltHn 'sport = :9128') ]] || fail "port 9128 in use"
    [[ $(redis-cli -n 5 dbsize) == 0 ]] || fail "Redis DB 5 already in use"
    [[ $(psql_admin -c "SELECT count(*) FROM pg_roles WHERE rolname='water_delivery'") == 0 ]] || fail "role in use"
    [[ $(psql_admin -c "SELECT count(*) FROM pg_database WHERE datname='water_delivery'") == 0 ]] || fail "database in use"
    install -d -m 0755 "$conf"
    touch "$conf/.managed"
fi

if ! id water-delivery >/dev/null 2>&1; then
    useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin water-delivery
fi
if ! id water-publish >/dev/null 2>&1; then
    useradd --system --user-group --no-create-home --home-dir "$publisher" --shell /bin/sh water-publish
fi
install -d -o root -g root -m 0755 "$publisher" "$publisher/.ssh" /srv/water-delivery
install -d -o water-publish -g water-publish -m 0755 "$app" "$app/releases" "$app/assets"
install -d -o root -g root -m 0755 /srv/water-delivery/media
install -d -o water-delivery -g water-delivery -m 0755 /srv/water-delivery/media/products
if [[ ! -d /usr/local/libexec ]]; then install -d -m 0755 /usr/local/libexec; fi
install -o root -g root -m 0755 release.py /usr/local/libexec/water-release
install -o root -g root -m 0440 water-publish.sudoers /etc/sudoers.d/water-delivery
printf 'restrict,command="/usr/local/libexec/water-release" %s\n' "$pub" > "$publisher/.ssh/authorized_keys.tmp"
chmod 0644 "$publisher/.ssh/authorized_keys.tmp"
mv -f "$publisher/.ssh/authorized_keys.tmp" "$publisher/.ssh/authorized_keys"

echo 'Preparing the water database and operator credential'
if [[ ! -e $conf/server.env ]]; then
    {
        printf 'DB_PASSWORD=%s\n' "$(openssl rand -hex 32)"
        printf 'MERCHANT_TOKEN=%s\n' "$(openssl rand -hex 32)"
    } > "$conf/server.env.tmp"
    mv "$conf/server.env.tmp" "$conf/server.env"
fi
chmod 0600 "$conf/server.env"
password=$(sed -n 's/^DB_PASSWORD=//p' "$conf/server.env")
merchant=$(sed -n 's/^MERCHANT_TOKEN=//p' "$conf/server.env")
[[ $password =~ ^[0-9a-f]{64}$ && $merchant =~ ^[0-9a-f]{64}$ ]] || fail "invalid credentials"
if [[ $(psql_admin -c "SELECT count(*) FROM pg_roles WHERE rolname='water_delivery'") == 0 ]]; then
    PGPASSWORD="$password" psql_admin <<'SQL'
\getenv pass PGPASSWORD
SET password_encryption = 'scram-sha-256';
CREATE ROLE water_delivery LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD :'pass';
SQL
fi
if [[ $(psql_admin -c "SELECT count(*) FROM pg_database WHERE datname='water_delivery'") == 0 ]]; then
    psql_admin -c "CREATE DATABASE water_delivery OWNER water_delivery"
fi
[[ $(psql_admin -c "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname='water_delivery'") == water_delivery ]] ||
    fail "database ownership mismatch"
psql_admin -c "REVOKE CONNECT, TEMPORARY ON DATABASE water_delivery FROM PUBLIC"
PGPASSWORD="$password" psql -XqAt -h 127.0.0.1 -U water_delivery -d water_delivery -c 'SELECT 1' >/dev/null
printf '%s\n' "$merchant" | runuser -u "$operator" -- /bin/sh -ec '
    umask 077
    mkdir -p "$1/.config/water-delivery"
    cat > "$1/.config/water-delivery/merchant-token"
    chmod 0600 "$1/.config/water-delivery/merchant-token"
' sh "$home"
unset password merchant

install -m 0644 config.yaml "$conf/config.yaml"
install -m 0644 water-delivery.service /etc/systemd/system/water-delivery.service
systemctl daemon-reload
systemctl enable water-delivery.service
echo 'Installing and checking the first release'
init=/run/water-delivery-init.env
trap 'rm -f -- "$init"' EXIT
if [[ ! -f $conf/.initialized ]]; then
    printf 'AUTO_MIGRATE=true\nSEED_CATALOG=true\n' > "$init"
fi
(cd / && runuser -u water-publish -- env SSH_ORIGINAL_COMMAND="publish $1 $2" /usr/local/libexec/water-release) < release.zip
rm -f -- "$init"
touch "$conf/.initialized"
trap - EXIT

echo 'Validating Nginx'
if [[ -f $site ]]; then cp -p "$site" "$conf/previous-nginx.conf"; fi
install -m 0644 water.conf "$site"
if ! nginx -t || ! systemctl reload nginx; then
    if [[ -f $conf/previous-nginx.conf ]]; then
        install -m 0644 "$conf/previous-nginx.conf" "$site"
    else
        rm -f -- "$site"
    fi
    fail "Nginx configuration rejected"
fi
systemctl is-active --quiet water-delivery.service
echo 'Water delivery installed. The operator credential is in ~/.config/water-delivery/merchant-token.'
