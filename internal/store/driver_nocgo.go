// driver_nocgo.go
//go:build !cgo || windows

package store

import _ "modernc.org/sqlite"

const driverName = "sqlite"
