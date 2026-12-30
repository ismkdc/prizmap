#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
out="$PWD/../charge-bridge"
(cd bridge && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$out/charge-bridge" .)
docker build -q -t charge-hook-build hook >/dev/null
compile() {
  tar -c hook | docker run --rm -i --entrypoint sh charge-hook-build -c "mkdir /tmp/src && cd /tmp/src && tar x && x86_64-linux-gnu-$1 -o /tmp/out hook/$2 $3 && cat /tmp/out" >"$out/$4"
}
compile 'g++ -std=c++14 -O2 -fPIC -shared -static-libstdc++ -static-libgcc -Wall -s' hook.cpp -ldl charge-hook.so
compile 'gcc -O2 -static -Wall -s' inject.c '' charge-inject
chmod 755 "$out"/charge{.sh,-bridge,-inject,-hook.so}
COPYFILE_DISABLE=1 tar --uid 0 --gid 0 --uname root --gname root --exclude .DS_Store -C .. -czf ../charge-bridge.tar.gz charge-bridge
