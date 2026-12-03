package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	httputils "github.com/Hacinsl/httpUtils"
	ssoapi "github.com/Hacinsl/ssoAPI"
	"github.com/Hacinsl/ssoServer/config"
	"github.com/Hacinsl/ssoServer/logger"
	"github.com/google/uuid"
)

// validateTgc 用一次 GET /login 判断 TGC 是否仍然有效。
func validateTgc(tgc string) bool {
	if tgc == "" {
		return false
	}

	resp, _ := httputils.GetResp("https://sso.ecnu.edu.cn/login", nil,
		&map[string]string{
			"SOURCEID_TGC": tgc,
		},
		&map[string]string{
			"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:160.0) Gecko/20100101 Firefox/160.0",
		},
	)
	if resp == nil {
		return false
	}

	loc, _ := resp.Location()
	if resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest && loc != nil {
		// 登录页自身的跳转（如 http://sso.ecnu.edu.cn/login）不代表 TGC 有效，需排除。
		return !(loc.Host == "sso.ecnu.edu.cn" && strings.HasPrefix(loc.Path, "/login"))
	}

	// 200 表示 CAS 返回了登录页，其余状态码均视为无法确认有效。
	return false
}

type flight struct {
	done chan struct{}
	tgc  string
	err  error
}

var (
	flightMu sync.Mutex
	flights  = make(map[uuid.UUID]*flight)
)

// refreshTgc 用 Passkey 换新 TGC；同一 uuid 的并发调用合并为一次登录。
func refreshTgc(u uuid.UUID) (string, error) {
	flightMu.Lock()
	if f, ok := flights[u]; ok {
		// 如果当前换 TGC 请求已经被处理，则阻塞并等待结果
		flightMu.Unlock()
		<-f.done
		return f.tgc, f.err
	}

	// 如果当前换 TGC 请求还未被处理，则自己处理并创建通道用于通知后续等待者
	f := &flight{done: make(chan struct{})}
	flights[u] = f
	flightMu.Unlock()

	f.tgc, f.err = loginWithPasskey(u)

	flightMu.Lock()
	delete(flights, u)
	flightMu.Unlock()
	close(f.done)

	return f.tgc, f.err
}

func loginWithPasskey(u uuid.UUID) (string, error) {
	// 该操作会写用户 Passkey，极端情况下可能与注册并发，因此需要加锁保护
	unlock := config.Users.LockUser(u)
	defer unlock()

	user, ok := config.Users.Get(u)
	if !ok {
		return "", fmt.Errorf("user %s does not exist", u)
	}

	resp, err := ssoapi.GetTgcWithPasskey(&ssoapi.CasOptions{Passkey: user.Passkey})
	if err != nil {
		return "", err
	}

	config.Users.Update(u, func(x *config.User) {
		x.Tgc = resp.SourceID
		x.Passkey = resp.Passkey // 回写签名计数，避免下次重发旧计数
	})
	config.C.Update()

	return resp.SourceID, nil
}

type tgcSuccessResponse struct {
	Tgc string `json:"tgc"`
}

// TgcWithCheck 优先使用本地TGC，失效则用用户TGC，再失效用 Passkey 换新 TGC。
func TgcWithCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
		return
	}

	u, err := uuid.Parse(r.URL.Query().Get("uuid"))
	if err != nil {
		logger.Warn("Invalid uuid %q in %s.", r.URL.Query().Get("uuid"), reqSource(r))
		replyErr(w, r, http.StatusBadRequest, "Invalid uuid.")
		return
	}
	clientTgc := r.URL.Query().Get("tgc")

	user, ok := config.Users.Get(u)
	if !ok {
		logger.Warn("User not found for uuid %s in %s.", u, reqSource(r))
		replyErr(w, r, http.StatusBadRequest, "User does not exist.")
		return
	}
	localTgc := user.Tgc

	// 1. 优先复用本地 TGC。
	if localTgc != "" && validateTgc(localTgc) {
		logger.Info("Reused local TGC for user %q (uuid %s).", user.Passkey.Username, u)
		replyOK(w, r, tgcSuccessResponse{Tgc: localTgc})
		return
	}

	// 2. 本地不可用，再试客户端 TGC；与本地相同说明刚验证过已失效，直接跳过。
	if clientTgc != "" && clientTgc != localTgc && validateTgc(clientTgc) {
		logger.Info("Adopted client TGC for user %q (uuid %s).", user.Passkey.Username, u)
		config.Users.Update(u, func(x *config.User) { x.Tgc = clientTgc })
		config.C.Update()
		replyOK(w, r, tgcSuccessResponse{Tgc: clientTgc})
		return
	}

	// 3. 两者都不可用，退回 Passkey 重新登录。
	logger.Info("TGC of user %q (uuid %s) is stale, logging in with passkey.", user.Passkey.Username, u)
	newTgc, err := refreshTgc(u)
	if err != nil {
		logger.Error("Failed to get TGC with passkey for user %q (uuid %s): %v.", user.Passkey.Username, u, err)
		replyErr(w, r, http.StatusInternalServerError, "Failed to get TGC.")
		return
	}

	logger.Info("Passkey login succeeded for user %q (uuid %s).", user.Passkey.Username, u)
	replyOK(w, r, tgcSuccessResponse{Tgc: newTgc})
}

// Tgc 直接用 Passkey 换 TGC。
func Tgc(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
		return
	}

	u, err := uuid.Parse(r.URL.Query().Get("uuid"))
	if err != nil {
		logger.Warn("Invalid uuid %q in %s.", r.URL.Query().Get("uuid"), reqSource(r))
		replyErr(w, r, http.StatusBadRequest, "Invalid uuid.")
		return
	}

	user, ok := config.Users.Get(u)
	if !ok {
		logger.Warn("User not found for uuid %s in %s.", u, reqSource(r))
		replyErr(w, r, http.StatusBadRequest, "User does not exist.")
		return
	}

	newTgc, err := refreshTgc(u)
	if err != nil {
		logger.Error("Failed to get TGC with passkey for user %q (uuid %s): %v.", user.Passkey.Username, u, err)
		replyErr(w, r, http.StatusInternalServerError, "Failed to get TGC.")
		return
	}

	logger.Info("Passkey login succeeded for user %q (uuid %s).", user.Passkey.Username, u)
	replyOK(w, r, tgcSuccessResponse{Tgc: newTgc})
}
