#!/bin/sh
set -eu
umask 077
export LC_ALL=C

usage() {
  cat >&2 <<USAGE
用法
  $0 init-ca CA目录
  $0 issue CA目录 输出目录 DNS:名称或IP:地址 [更多SAN]
  $0 csr 输出目录 DNS:名称或IP:地址 [更多SAN]
USAGE
  exit 2
}

fail() { printf '%s\n' "$*" >&2; exit 1; }

mode=${1:-}
case "$mode" in
  init-ca) [ "$#" -eq 2 ] || usage; output=$2 ;;
  issue) [ "$#" -ge 4 ] || usage; ca=$2; output=$3; shift 3 ;;
  csr) [ "$#" -ge 3 ] || usage; output=$2; shift 2 ;;
  *) usage ;;
esac

command -v openssl >/dev/null 2>&1 || fail '需要 OpenSSL'
[ ! -e "$output" ] && [ ! -L "$output" ] || fail "输出目录已存在：$output"
work=$(mktemp -d "${TMPDIR:-/tmp}/monitoring-tls.XXXXXX")
trap 'rm -rf -- "$work"' EXIT
trap 'exit 1' HUP INT TERM

if [ "$mode" = init-ca ]; then
  cat > "$work/ca.cnf" <<'CONFIG'
[req]
distinguished_name = dn
prompt = no
x509_extensions = ca_extensions
[dn]
CN = Monitoring Private Root CA
[ca_extensions]
basicConstraints = critical,CA:true,pathlen:0
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
CONFIG
  openssl genpkey -quiet -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out "$work/ca.key"
  openssl req -new -x509 -sha256 -days 3650 -config "$work/ca.cnf" -key "$work/ca.key" -out "$work/ca.pem"
  mkdir -m 700 -- "$output"
  mv -- "$work/ca.pem" "$work/ca.key" "$output/"
  printf 'CA 证书 %s/ca.pem\nCA 私钥 %s/ca.key\n' "$output" "$output"
  exit
fi

san=''
for entry do
  case "$entry" in
    DNS:*)
      name=${entry#DNS:}
      case "$name" in
        ''|*[!a-zA-Z0-9.-]*) fail "无效 DNS SAN：$entry" ;;
      esac ;;
    IP:*)
      ip=${entry#IP:}
      case "$ip" in
        ''|*[!0-9a-fA-F:.]*) fail "无效 IP SAN：$entry" ;;
      esac ;;
    *) fail "SAN 须使用 DNS: 或 IP:：$entry" ;;
  esac
  san=${san:+$san,}$entry
done

# CSR 和签发证书采用同一组 SAN。签发时显式设置服务端用途与证书约束。
cat > "$work/server.cnf" <<CONFIG
[req]
distinguished_name = dn
prompt = no
req_extensions = request_extensions
[dn]
CN = ${1#*:}
[request_extensions]
subjectAltName = $san
[server_extensions]
subjectAltName = $san
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature,keyEncipherment
extendedKeyUsage = serverAuth
subjectKeyIdentifier = hash
authorityKeyIdentifier = keyid,issuer
CONFIG
if [ "$mode" = issue ]; then
  [ -r "$ca/ca.pem" ] && [ -r "$ca/ca.key" ] || fail "需要 $ca/ca.pem 和 $ca/ca.key"
  openssl x509 -in "$ca/ca.pem" -noout -checkend 31536000 >/dev/null || fail 'CA 已失效或剩余有效期不足 365 天'
fi

openssl genpkey -quiet -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$work/app.key"
openssl req -new -sha256 -config "$work/server.cnf" -key "$work/app.key" -out "$work/app.csr"
if [ "$mode" = csr ]; then
  mkdir -m 700 -- "$output"
  mv -- "$work/app.key" "$work/app.csr" "$output/"
  printf '证书签名请求 %s/app.csr\nApp 私钥 %s/app.key\n' "$output" "$output"
else
  serial=$(openssl rand -hex 16)
  openssl x509 -req -sha256 -days 365 -in "$work/app.csr" -CA "$ca/ca.pem" -CAkey "$ca/ca.key" \
    -set_serial "0x$serial" -extfile "$work/server.cnf" -extensions server_extensions -out "$work/app.pem"
  openssl verify -purpose sslserver -CAfile "$ca/ca.pem" "$work/app.pem" >/dev/null
  mkdir -m 700 -- "$output"
  mv -- "$work/app.pem" "$work/app.key" "$output/"
  printf 'App 证书 %s/app.pem\nApp 私钥 %s/app.key\n签发 CA %s/ca.pem\n' "$output" "$output" "$ca"
fi
