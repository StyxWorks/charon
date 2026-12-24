#!/bin/sh
# Marker upstream for the path-prefix E2E services (GitHub #2222): upstream-main, upstream-deploy, upstream-oauth.
#
# busybox `nc -lk -e` runs this once per connection, with the marker as $1. It reads the request head up to the
# blank line and drains the body by Content-Length before it replies. Replying before the request is read lets the
# Go transport in Caddy see an unsolicited response on the idle connection and answer 502.
marker="$1"
cr=$(printf '\r')
clen=0

while IFS= read -r line; do
  line=${line%"$cr"}
  [ -z "$line" ] && break
  case "$line" in
    [Cc]ontent-[Ll]ength:*)
      clen=$(printf '%s' "${line#*:}" | tr -d ' \r')
      ;;
  esac
done

case "$clen" in
  ''|*[!0-9]*) clen=0 ;;
esac
if [ "$clen" -gt 0 ]; then
  head -c "$clen" > /dev/null
fi

printf 'HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %s\r\nConnection: close\r\n\r\n%s' \
  "${#marker}" "$marker"
