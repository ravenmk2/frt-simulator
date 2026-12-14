package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/ravenmk2/frt-simulator/internal/store"
)

type testAPI struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
}

func (api *testAPI) call(path, body string, status int) string {
	api.t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, "/api/"+path, bytes.NewBufferString(body))
	if api.cookie != nil {
		r.AddCookie(api.cookie)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.h.ServeHTTP(w, r)
	if w.Code != status {
		api.t.Fatalf("%s %s returned %d, expected %d: %s", method, path, w.Code, status, w.Body.String())
	}
	if cookies := w.Result().Cookies(); len(cookies) > 0 {
		api.cookie = cookies[0]
	}
	return w.Body.String()
}
func newTest(t *testing.T) (*testAPI, *store.Store) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, e := store.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	h, closeApp, e := New(context.Background(), db)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { closeApp(); _ = db.Close() })
	return &testAPI{t: t, h: h}, db
}

const setupBody = `{"username":"root","password":"test-pass-01"}`

func TestAccessAndAudit(t *testing.T) {
	api, _ := newTest(t)
	api.call("devices", "", 401)
	if api.call("me", "", 200) != `{"setup":true}` {
		t.Fatal("setup should be required")
	}
	api.call("setup", setupBody, 200)
	if api.cookie == nil || !api.cookie.HttpOnly || api.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("missing session protection")
	}
	api.call("setup", setupBody, 409)
	api.call("users", `{"username":"root","role":"admin","id":1,"disabled":true}`, 400)
	api.call("users", `{"username":"editor","role":"operator","password":"operator-test"}`, 200)
	op := testAPI{t: t, h: api.h}
	op.call("login", `{"username":"editor","password":"operator-test"}`, 200)
	op.call("users", "", 403)
	op.call("audit", "", 403)
	op.call("storage/gc", "{}", 403)
	op.call("groups", `{"name":"北门"}`, 200)
	if !strings.Contains(api.call("groups", "", 200), "北门") {
		t.Fatal("resources not shared")
	}
	api.call("users", `{"id":2,"username":"editor","role":"operator","disabled":true}`, 200)
	op.call("devices", "", 401)
	audit := api.call("audit", "", 200)
	if !strings.Contains(audit, "北门") || !strings.Contains(audit, "editor") || strings.Contains(audit, "operator-test") {
		t.Fatal(audit)
	}
	api.call("logout", "{}", 200)
	api.call("me", "", 200)
	api.call("users", "", 401)
}
func TestDeviceCopyAndTransactionalBatch(t *testing.T) {
	t.Setenv("FRT_RESERVED_IDS", "real, reserved")
	api, db := newTest(t)
	api.call("setup", setupBody, 200)
	api.call("devices", `{"devices":[{"id":"x"},{"id":"reserved"}]}`, 400)
	api.call("devices", `{"devices":[{"id":"x"},{"id":"x"}]}`, 400)
	if api.call("devices", "", 200) != "[]" {
		t.Fatal("partial batch was committed")
	}
	api.call("templates", `{"name":"network","config":{"password":"private-credential","username":"user"}}`, 200)
	var v []library
	if e := json.Unmarshal([]byte(api.call("templates", "", 200)), &v); e != nil || len(v) != 1 || v[0].Config.Password != "" {
		t.Fatal("template secret returned")
	}
	api.call("devices", `{"devices":[{"id":"a","templateId":"`+v[0].ID+`","config":{"heartbeat":120}}]}`, 200)
	api.call("devices", `{"devices":[{"id":"b","copyFrom":"a"},{"id":"c","copyFrom":"a","config":{"broker":"tcp://example.invalid:1883"}}]}`, 200)
	if strings.Contains(api.call("devices", "", 200), "private-credential") {
		t.Fatal("broker password in response")
	}
	b, e := db.Device("b")
	if e != nil || b.Config.Password != "private-credential" || b.Config.Heartbeat != 120 {
		t.Fatal("copy did not preserve settings")
	}
	c, e := db.Device("c")
	if e != nil || c.Config.Password != "" {
		t.Fatal("password reused for a different broker")
	}
	api.call("people", `{"ids":["a"],"people":[{"name":"Test","customId":"test"}]}`, 200)
	api.call("people/copy", `{"ids":["b"],"deviceId":"a","all":true}`, 200)
	api.call("people/delete", `{"deviceId":"a","all":true}`, 200)
	preview := api.call("recognize/preview", `{"deviceId":"b","customId":"test"}`, 200)
	if !strings.Contains(preview, "RecPush") || !strings.Contains(api.call("records", "", 200), `"total":0`) {
		t.Fatal("preview changed history")
	}
	api.call("recognize", `{"deviceId":"b","customId":"test","offline":true}`, 200)
	api.call("records/replay", `{"deviceId":"b","id":1}`, 400)
	if !strings.Contains(api.call("records", "", 200), "pending") {
		t.Fatal("no offline history")
	}
	api.call("devices/action", `{"ids":["b"],"action":"delete"}`, 200)
	if !strings.Contains(api.call("records", "", 200), `"total":0`) {
		t.Fatal("device cascade failed")
	}
}
func TestAuthenticatedEvents(t *testing.T) {
	api, db := newTest(t)
	api.call("setup", setupBody, 200)
	srv := httptest.NewServer(api.h)
	defer srv.Close()
	db.AppendMessage(store.Message{DeviceID: "a", Payload: "A"})
	db.AppendMessage(store.Message{DeviceID: "b", Payload: "B"})
	header := http.Header{"Cookie": []string{api.cookie.String()}}
	ws, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws?deviceId=b", header)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = ws.Close() }()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var frame struct{ Messages []store.Message }
	if e = ws.ReadJSON(&frame); e != nil || len(frame.Messages) != 1 || frame.Messages[0].DeviceID != "b" {
		t.Fatal(e, frame)
	}
	api.call("logout", "{}", 200)
	if _, _, e = ws.ReadMessage(); e == nil {
		t.Fatal("stream survived logout")
	}
}

func TestSharedTopicAndReplayStart(t *testing.T) {
	api, db := newTest(t)
	api.call("setup", setupBody, 200)
	api.call("devices", `{"devices":[{"id":"a","config":{"topic":"inbox"}},{"id":"b","config":{"topic":"inbox"}}]}`, 200)
	api.call("devices/action", `{"ids":["a","b"],"action":"start"}`, 400)
	a, _ := db.Device("a")
	if a.Enabled {
		t.Fatal("conflicting device was enabled")
	}
	api.call("devices/action", `{"ids":["a"],"action":"configure","config":{"doorMode":3}}`, 400)
	api.call("devices/action", `{"ids":["a"],"action":"configure","config":{"beginTime":"bad"}}`, 400)
	api.call("people", `{"ids":["a"],"people":[{"name":"bad","customId":"not,valid"}]}`, 400)
	for _, stamp := range []int64{10, 20} {
		if _, err := db.SaveRecord(store.Record{DeviceID: "a", Kind: "rec", State: "acked", Time: time.Unix(stamp, 0)}); err != nil {
			t.Fatal(err)
		}
	}
	body := `{"ids":["a"],"action":"configure","config":{"resume":true,"beginTime":"` + time.Unix(15, 0).Local().Format(time.DateTime) + `"}}`
	api.call("devices/action", body, 200)
	pending, e := db.FirstPending("a", "rec")
	if e != nil || pending.ID != 2 {
		t.Fatal("incorrect automatic recovery boundary", pending, e)
	}
	_, n, e := db.RecordsByTime("a", "rec", time.Unix(0, 0), time.Unix(25, 0), 0, 10)
	if e != nil || n != 1 {
		t.Fatal("manual replay must exclude pending", n, e)
	}
}

func TestDeleteDeviceWithReadOnlyManagementDB(t *testing.T) {
	api, db := newTest(t)
	api.call("setup", setupBody, 200)
	api.call("devices", `{"devices":[{"id":"a"},{"id":"b"}]}`, 200)
	api.call("tasks", `{"ids":["a","b"],"task":{"name":"paused-offline","mode":"random","minMs":100,"maxMs":100}}`, 200)
	if _, err := db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	api.call("devices/action", `{"ids":["a","unknown"],"action":"delete"}`, 400)
	if len(db.Tasks()) != 2 {
		t.Fatal("partial deletion")
	}
	api.call("devices/action", `{"ids":["a"],"action":"delete"}`, 200)
	if tasks := db.Tasks(); len(tasks) != 1 || tasks[0].Device != "b" {
		t.Fatal(tasks)
	}
	if audit := api.call("audit", "", 200); !strings.Contains(audit, "delete a") {
		t.Fatal(audit)
	}
}
