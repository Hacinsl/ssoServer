package handlers

import (
	"encoding/json"
	"io"
	"net/http"

	ssoapi "github.com/Hacinsl/ssoAPI"
	"github.com/Hacinsl/ssoServer/config"
	"github.com/Hacinsl/ssoServer/logger"
)

type registerRequest struct {
	Type    string          `json:"type"`
	Account account         `json:"account"`
	Passkey ssoapi.KeyStore `json:"passkey"`
}

type account struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Username 返回本次注册涉及的账号名：account 类型取 Account，passkey 类型取 Passkey 内的用户名。
func (req *registerRequest) Username() string {
	if req.Account.Username != "" {
		return req.Account.Username
	}
	return req.Passkey.Username
}

type registerSuccessReponse struct {
	Uuid    string          `json:"uuid"`
	Passkey ssoapi.KeyStore `json:"passkey"`
}

func Register(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		logger.Warn("Failed to read registration body in %s: %v.", reqSource(r), err)
		replyErr(w, r, http.StatusBadRequest, "Failed to read request body.")
		return
	}

	var req registerRequest
	if err := json.Unmarshal(body, &req); err != nil {
		logger.Warn("Failed to parse registration body in %s: %v.", reqSource(r), err)
		replyErr(w, r, http.StatusBadRequest, "Invalid request body.")
		return
	}
	logger.Debug("Registration request in %s: type=%q, username=%q.", reqSource(r), req.Type, req.Username())

	// 注册会改写 Passkey，与并发登录的回写互斥；新用户尚无 uuid，无需加锁。
	if name := req.Username(); name != "" {
		if u, ok := config.Users.FindByUsername(name); ok {
			unlock := config.Users.LockUser(u.Uuid)
			defer unlock()
		}
	}

	switch req.Type {
	case "passkey":
		if !validatePasskey(&req.Passkey) {
			logger.Warn("Invalid passkey for user %q in %s.", req.Passkey.Username, reqSource(r))
			replyErr(w, r, http.StatusUnauthorized, "Invalid passkey.")
			return
		}
		u, created := config.Users.Upsert(req.Passkey)
		if created {
			logger.Info("Registered new user %q (uuid %s) via passkey.", u.Passkey.Username, u.Uuid)
		} else {
			logger.Info("Re-registered existing user %q (uuid %s) via passkey.", u.Passkey.Username, u.Uuid)
		}
		config.C.Update()
		replyOK(w, r, registerSuccessReponse{Uuid: u.Uuid.String(), Passkey: u.Passkey})
		return

	case "account":
		ok, tgc := validateAccount(&req.Account)
		if !ok {
			logger.Warn("Invalid account credentials for user %q in %s.", req.Account.Username, reqSource(r))
			replyErr(w, r, http.StatusUnauthorized, "Invalid account.")
			return
		}
		resp, err := ssoapi.GetPasskeyWithTgc(&ssoapi.CasOptions{SourceID: tgc, Account: req.Account.Username, Password: req.Account.Password})
		if err != nil {
			logger.Error("Failed to get passkey for user %q in %s: %v.", req.Account.Username, reqSource(r), err)
			replyErr(w, r, http.StatusInternalServerError, "Failed to get passkey.")
			return
		}
		u, created := config.Users.Upsert(resp.Passkey)
		if created {
			logger.Info("Registered new user %q (uuid %s) via account.", u.Passkey.Username, u.Uuid)
		} else {
			logger.Info("Re-registered existing user %q (uuid %s) via account.", u.Passkey.Username, u.Uuid)
		}
		config.C.Update()
		replyOK(w, r, registerSuccessReponse{Uuid: u.Uuid.String(), Passkey: u.Passkey})
		return

	default:
		logger.Warn("Unknown registration type %q for username %q in %s.", req.Type, req.Username(), reqSource(r))
		replyErr(w, r, http.StatusBadRequest, "Unknown registration type.")
	}
}

// validatePasskey 用一次断言确认 Passkey 可用，并把更新后的计数回写到调用方。
func validatePasskey(key *ssoapi.KeyStore) bool {
	resp, err := ssoapi.GetTgcWithPasskey(&ssoapi.CasOptions{Passkey: *key})
	if err != nil || resp.SourceID == "" {
		return false
	}
	*key = resp.Passkey // 更新计次
	return true
}

func validateAccount(account *account) (bool, string) {
	resp, err := ssoapi.GetTicketWithAccount(&ssoapi.CasOptions{Account: account.Username, Password: account.Password})
	if err != nil || resp.SourceID == "" {
		return false, ""
	}
	return true, resp.SourceID
}
