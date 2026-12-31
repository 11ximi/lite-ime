#!/bin/sh
set -eu
go run ./tools/ci build windows/amd64 "$@"
