FROM golang:1.26-alpine AS builder
WORKDIR /src
ARG GOPROXY=https://proxy.golang.org,direct
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/frt-lab .

FROM scratch
COPY --from=builder /out/frt-lab /frt-lab
USER 10001:10001
ENTRYPOINT ["/frt-lab"]
