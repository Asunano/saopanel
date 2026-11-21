#!/bin/sh
set -eu
exec /usr/bin/systemd-socket-activate -l 127.0.0.1:18081 --accept /bin/sh -c 'read line <&3 || exit 0; printf "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok" >&3'