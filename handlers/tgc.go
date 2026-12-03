package handlers

import (
	"net/http"
	"strings"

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

type tgcSuccessResponse struct {
	Tgc string `json:"tgc"`
}

// TgcWithCheck 优先复用客户端传入的 TGC；TGC 失效时退回用 Passkey 重新登录。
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
	tgc := r.URL.Query().Get("tgc")

	// 在临界区外事先校验
	valid := validateTgc(tgc)

	// 锁定用户状态，避免并发修改
	unlock := config.Users.LockUser(u)
	defer unlock()

	user, ok := config.Users.Get(u)
	if !ok {
		logger.Warn("User not found for uuid %s in %s.", u, reqSource(r))
		replyErr(w, r, http.StatusBadRequest, "User does not exist.")
		return
	}

	if valid {
		logger.Info("Reused valid TGC for user %q (uuid %s).", user.Passkey.Username, u)
		config.Users.Update(u, func(x *config.User) { x.Tgc = tgc })
		config.C.Update()
		replyOK(w, r, tgcSuccessResponse{Tgc: tgc})
		return
	}

	logger.Info("TGC of user %q (uuid %s) is stale, logging in with passkey.", user.Passkey.Username, u)
	resp, err := ssoapi.GetTgcWithPasskey(&ssoapi.CasOptions{Passkey: user.Passkey})
	if err != nil {
		logger.Error("Failed to get TGC with passkey for user %q (uuid %s): %v.", user.Passkey.Username, u, err)
		replyErr(w, r, http.StatusInternalServerError, "Failed to get TGC.")
		return
	}

	config.Users.Update(u, func(x *config.User) {
		x.Tgc = resp.SourceID
		x.Passkey = resp.Passkey // ssoAPI 在登录后已把 SignCount+1，不回写下次会重发旧计数
	})
	config.C.Update()

	logger.Info("Passkey login succeeded for user %q (uuid %s).", user.Passkey.Username, u)
	replyOK(w, r, tgcSuccessResponse{Tgc: resp.SourceID})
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

	unlock := config.Users.LockUser(u)
	defer unlock()

	user, ok := config.Users.Get(u)
	if !ok {
		logger.Warn("User not found for uuid %s in %s.", u, reqSource(r))
		replyErr(w, r, http.StatusBadRequest, "User does not exist.")
		return
	}
	resp, err := ssoapi.GetTgcWithPasskey(&ssoapi.CasOptions{Passkey: user.Passkey})
	if err != nil {
		logger.Error("Failed to get TGC with passkey for user %q (uuid %s): %v.", user.Passkey.Username, u, err)
		replyErr(w, r, http.StatusInternalServerError, "Failed to get TGC.")
		return
	}

	config.Users.Update(u, func(x *config.User) {
		x.Tgc = resp.SourceID
		x.Passkey = resp.Passkey // 回写签名计数，避免每次登录都依赖 SignCountRetry 重试
	})
	config.C.Update()

	logger.Info("Passkey login succeeded for user %q (uuid %s).", user.Passkey.Username, u)
	replyOK(w, r, tgcSuccessResponse{Tgc: resp.SourceID})
}
