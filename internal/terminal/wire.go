// Package terminal runs one independent MQTT session per simulated device.
package terminal

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

const (
	maxDownlink = 1 << 20
	deviceTime  = "2006-01-02 15:04:05"
	isoTime     = "2006-01-02T15:04:05"
)

type fields = map[string]any

// The firmware accepts numbers and decimal strings in the same request.
func text(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case int:
		return strconv.Itoa(n)
	case int64:
		return strconv.FormatInt(n, 10)
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	default:
		return ""
	}
}

func number(v any, fallback int) int {
	if n, err := strconv.Atoi(text(v)); err == nil {
		return n
	}
	return fallback
}

func localTime(v any) (time.Time, error) {
	var t time.Time
	var err error
	for _, layout := range []string{deviceTime, isoTime, time.RFC3339, "2006-01-02T3:04:05"} {
		if t, err = time.ParseInLocation(layout, text(v), time.Local); err == nil {
			break
		}
	}
	return t, err
}

func message(op string, info fields) fields {
	return fields{"operator": op, "info": info}
}

func reply(req fields, id string, extra fields) fields {
	if extra == nil {
		extra = fields{}
	}
	extra["facesluiceId"] = id
	extra["result"] = "ok"
	out := message(text(req["operator"])+"-Ack", extra)
	out["messageId"] = req["messageId"]
	if req["operator"] != "GetSysTime" {
		out["code"] = "200"
	}
	return out
}

func failure(req fields, id string, code int, detail string) fields {
	out := reply(req, id, fields{"detail": detail})
	out["code"] = strconv.Itoa(code)
	out["info"].(fields)["result"] = "fail"
	return out
}

// Keep the WebSocket trace independent of the size and content of photos,
// identity fields, credentials and download URLs.
func summary(packet fields, size int) string {
	b, _ := json.Marshal(redact(packet, 0))
	if len(b) > 8192 {
		b, _ = json.Marshal(fields{"operator": text(packet["operator"]), "bytes": size})
	}
	return string(b)
}

func redact(src fields, depth int) fields {
	out := make(fields, min(len(src), 64))
	for k, v := range src {
		if len(out) >= 64 || len(k) > 64 {
			continue
		}
		switch strings.ToLower(k) {
		case "pic", "picuri", "username", "password", "personalpassword", "keypassword", "idcard", "telnum1", "telnum", "rfidcard", "cardnum2", "birthday", "address", "native", "notes", "personname", "name", "customid", "showinfo", "uid":
			out[k] = "[redacted]"
			continue
		}
		switch value := v.(type) {
		case fields:
			if depth < 1 {
				out[k] = redact(value, depth+1)
			}
		case []fields:
			out[k] = fields{"count": len(value)}
		case []any:
			out[k] = fields{"count": len(value)}
		case string:
			if len(value) > 256 || strings.Contains(value, "://") {
				out[k] = "[redacted]"
			} else {
				out[k] = value
			}
		default:
			out[k] = v
		}
	}
	return out
}
