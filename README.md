# frt-simulator

[![Test](https://github.com/ravenmk2/frt-simulator/actions/workflows/test.yml/badge.svg)](https://github.com/ravenmk2/frt-simulator/actions/workflows/test.yml) [![Release](https://img.shields.io/github/v/release/ravenmk2/frt-simulator)](https://github.com/ravenmk2/frt-simulator/releases) [![License](https://img.shields.io/github/license/ravenmk2/frt-simulator)](LICENSE)

Face recognition terminal simulator

## Quick Start

```sh
docker run -d \
  --name frt-simulator \
  --restart unless-stopped \
  -p 8080:8080 \
  ghcr.io/ravenmk2/frt-simulator:latest
```

Open http://localhost:8080 in your browser to access the web interface.
