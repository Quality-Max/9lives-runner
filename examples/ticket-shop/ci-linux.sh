#!/bin/sh
# Run from the ticket-shop directory on a disposable Linux x86-64 runner.
set -eu

tools=$(mktemp -d)
trap 'rm -rf "$tools"' EXIT
curl -fsSL https://github.com/Quality-Max/9lives-runner/releases/download/v0.11.0/9l-linux-amd64.tar.gz -o "$tools/cli.tar.gz"
printf '%s  %s\n' 7245e3a5d40b35d207d59e2f270db0959daed9f3d8d95ef745a5490714647ab3 "$tools/cli.tar.gz" | sha256sum --check -
tar -xzf "$tools/cli.tar.gz" -C "$tools" 9l-linux-amd64/9l
export PATH="$tools/9l-linux-amd64:$PATH"

npm ci --ignore-scripts
npm exec -- playwright install --with-deps chromium
9l --version
9l doctor
npm run test:playwright
npm test
npm run test:faults
