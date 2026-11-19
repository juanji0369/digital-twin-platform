#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
test "$(protoc --version)" = 'libprotoc 32.1'
test "$(protoc-gen-go --version)" = 'protoc-gen-go v1.36.9'
test "$(protoc-gen-go-grpc --version)" = 'protoc-gen-go-grpc 1.5.1'

case "${1:-}" in
  '') output=.;;
  --check)
    output=$(mktemp -d)
    trap 'rm -rf -- "$output"' EXIT
    ;;
  *) printf '用法 %s [--check]\n' "$0" >&2; exit 2;;
esac

protoc --go_out="$output" --go_opt=paths=source_relative \
  --go-grpc_out="$output" --go-grpc_opt=paths=source_relative api/monitoring/monitoring.proto

if [ "$output" != . ]; then
  diff -u api/monitoring/monitoring.pb.go "$output/api/monitoring/monitoring.pb.go"
  diff -u api/monitoring/monitoring_grpc.pb.go "$output/api/monitoring/monitoring_grpc.pb.go"
fi
