package server

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

type user struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
}
type account struct {
	user
	Password string `json:"password"`
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func tokenHash(token string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(token))) }
func credentials(a account) (string, error) {
	if strings.TrimSpace(a.Username) == "" || len(a.Username) > 64 {
		return "", errors.New("请输入用户名，最多 64 字节")
	}
	if len(a.Password) < 8 || len(a.Password) > 72 {
		return "", errors.New("密码须为 8 至 72 字节")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(a.Password), bcrypt.DefaultCost)
	return string(hash), err
}

const cookieName = "frt_session"

func (a *app) current(c *gin.Context) (user, error) {
	var u user
	token, e := c.Cookie(cookieName)
	if e != nil {
		return u, e
	}
	e = a.db.QueryRow(`SELECT u.id,u.username,u.role FROM user u JOIN session s ON u.id=s.user_id
 WHERE s.token=? AND s.expires>? AND u.disabled=0`, tokenHash(token), time.Now().Unix()).Scan(&u.ID, &u.Username, &u.Role)
	return u, e
}
func (a *app) me(c *gin.Context) {
	if u, e := a.current(c); e == nil {
		c.JSON(200, gin.H{"user": u, "setup": false})
		return
	}
	var count int
	if e := a.db.QueryRow("SELECT count(*) FROM user").Scan(&count); e != nil {
		fail(c, e)
		return
	}
	c.JSON(200, gin.H{"setup": count == 0})
}

func (a *app) audit(c *gin.Context, name string) {
	result := "ok"
	if c.Writer.Status() >= 400 {
		result = "failed"
	}
	_, _ = a.db.Audit.Exec("INSERT INTO audit(time,username,action,target,result) VALUES(?,?,?,?,?)", time.Now().UnixMilli(), name, c.FullPath(), c.GetString("target"), result)
}
func (a *app) require(c *gin.Context) {
	u, err := a.current(c)
	if err != nil {
		c.AbortWithStatusJSON(401, gin.H{"error": "请先登录"})
		return
	}
	c.Set("user", u)
	c.Next()
	if c.Request.Method == "POST" {
		a.audit(c, u.Username)
	}
}
func admin(c *gin.Context) {
	if c.MustGet("user").(user).Role != "admin" {
		c.AbortWithStatusJSON(403, gin.H{"error": "需要管理员权限"})
		return
	}
	c.Next()
}

type throttle struct {
	sync.Mutex
	attempts map[string]int
	until    time.Time
}

func (t *throttle) allow(ip string) bool {
	t.Lock()
	defer t.Unlock()
	if time.Now().After(t.until) {
		t.attempts = map[string]int{}
		t.until = time.Now().Add(time.Minute)
	}
	t.attempts[ip]++
	return t.attempts[ip] <= 30
}
func (a *app) login(c *gin.Context) {
	var in account
	if !bind(c, &in) {
		return
	}
	if !a.throttle.allow(c.ClientIP()) {
		c.AbortWithStatusJSON(429, gin.H{"error": "登录过于频繁，请稍后重试"})
		return
	}
	defer a.audit(c, in.Username)
	var u user
	if c.FullPath() == "/api/setup" {
		hash, err := credentials(in)
		if err != nil {
			fail(c, err)
			return
		}
		res, err := a.db.Exec("INSERT INTO user(username,password,role) SELECT ?,?,'admin' WHERE NOT EXISTS(SELECT 1 FROM user)", in.Username, hash)
		if err != nil {
			fail(c, err)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			c.AbortWithStatusJSON(409, gin.H{"error": "管理员已初始化"})
			return
		}
		u.ID, _ = res.LastInsertId()
		u.Username = in.Username
		u.Role = "admin"
	} else {
		var hash string
		err := a.db.QueryRow("SELECT id,username,role,password FROM user WHERE username=? AND disabled=0", in.Username).Scan(&u.ID, &u.Username, &u.Role, &hash)
		if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
			c.AbortWithStatusJSON(401, gin.H{"error": "账号或密码错误"})
			return
		}
	}
	token := randomToken()
	_, _ = a.db.Exec("DELETE FROM session WHERE expires<=?", time.Now().Unix())
	if _, e := a.db.Exec("INSERT INTO session VALUES(?,?,?)", tokenHash(token), u.ID, time.Now().Add(24*time.Hour).Unix()); e != nil {
		fail(c, e)
		return
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(cookieName, token, 86400, "/", "", c.Request.TLS != nil, true)
	c.JSON(200, u)
}
func (a *app) logout(c *gin.Context) {
	token, _ := c.Cookie(cookieName)
	_, _ = a.db.Exec("DELETE FROM session WHERE token=?", tokenHash(token))
	c.SetCookie(cookieName, "", -1, "/", "", c.Request.TLS != nil, true)
	ok(c)
}
func (a *app) users(c *gin.Context) {
	rows, err := a.db.Query("SELECT id,username,role,disabled FROM user ORDER BY id")
	if err != nil {
		fail(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	list := []user{}
	for rows.Next() {
		var u user
		if e := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Disabled); e != nil {
			fail(c, e)
			return
		}
		list = append(list, u)
	}
	c.JSON(200, list)
}
func (a *app) saveUser(c *gin.Context) {
	var in account
	if !bind(c, &in) {
		return
	}
	c.Set("target", in.Username)
	if in.Role != "operator" && in.Role != "admin" || strings.TrimSpace(in.Username) == "" || len(in.Username) > 64 {
		fail(c, errors.New("请检查用户名与角色"))
		return
	}
	var hash string
	var err error
	if in.ID == 0 || in.Password != "" {
		hash, err = credentials(in)
		if err != nil {
			fail(c, err)
			return
		}
	}
	err = a.db.Write(func(tx *sql.Tx) error {
		if in.ID == 0 {
			_, err := tx.Exec("INSERT INTO user(username,role,password,disabled) VALUES(?,?,?,?)", in.Username, in.Role, hash, in.Disabled)
			return err
		}
		if in.ID == c.MustGet("user").(user).ID && (in.Disabled || in.Role != "admin") {
			return errors.New("不能禁用自己或撤销自己的管理员权限")
		}
		r, err := tx.Exec("UPDATE user SET username=?,role=?,disabled=?,password=coalesce(nullif(?,''),password) WHERE id=?", in.Username, in.Role, in.Disabled, hash, in.ID)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n != 1 {
			return sql.ErrNoRows
		}
		if in.Disabled || hash != "" {
			_, err = tx.Exec("DELETE FROM session WHERE user_id=?", in.ID)
		}
		return err
	})
	finish(c, err)
}
func (a *app) audits(c *gin.Context) {
	offset, size := page(c)
	var total int
	if err := a.db.Audit.QueryRow("SELECT count(*) FROM audit").Scan(&total); err != nil {
		fail(c, err)
		return
	}
	rows, err := a.db.Audit.Query("SELECT time,username,action,target,result FROM audit ORDER BY id DESC LIMIT ? OFFSET ?", size, offset)
	if err != nil {
		fail(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	out := []gin.H{}
	for rows.Next() {
		var stamp int64
		var name, action, target, result string
		if e := rows.Scan(&stamp, &name, &action, &target, &result); e != nil {
			fail(c, e)
			return
		}
		out = append(out, gin.H{"time": time.UnixMilli(stamp), "username": name, "action": action, "target": target, "result": result})
	}
	c.JSON(200, gin.H{"items": out, "total": total})
}
func page(c *gin.Context) (int, int) {
	p, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))
	size = min(2000, max(1, size))
	return (min(100000000, max(p, 1)) - 1) * size, size
}
