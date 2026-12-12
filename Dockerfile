FROM alpine:3

RUN apk add --no-cache ca-certificates

COPY frt-simulator /usr/local/bin/frt-simulator

ENTRYPOINT ["frt-simulator"]
