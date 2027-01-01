#!/bin/sh
# Writes internal/pb from proto/. Needs uv and Go; the versions are fixed here so that everybody gets the same file.
set -eu
cd "$(dirname "$0")"
bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
GOBIN="$bin" go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
PATH="$bin:$PATH" uvx --python 3.13 --from grpcio-tools==1.76.0 python -m grpc_tools.protoc -Iproto \
  --go_out=. --go_opt=module=github.com/panoti/tikchat-go tiktok/im/v1/im.proto
