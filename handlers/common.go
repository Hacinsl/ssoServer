package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Hacinsl/ssoServer/logger"
)

// message 是所有接口统一的响应体：Ok 表示是否成功，Msg 承载业务数据或错误信息。
type message struct {
	Ok  bool            `json:"ok"`
	Msg json.RawMessage `json:"msg,omitempty"`
}

// newMessage 把任意 payload 序列化进 Msg；payload 为 nil 时该字段省略。
func newMessage(ok bool, payload any) message {
	m := message{Ok: ok}
	if payload == nil {
		return m
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		// payload 无法序列化时降级成通用错误，避免返回 ok=true 的空响应，也不把内部细节透给客户端
		logger.Error("Failed to encode response payload: %v.", err)
		raw, _ = json.Marshal("Internal server error.")
		m.Ok = false
	}
	m.Msg = raw
	return m
}

// reqSource 汇总「方法 + 路径」，让每条日志都能定位到具体接口。
func reqSource(r *http.Request) string {
	return fmt.Sprintf("%s %s", r.Method, r.URL.Path)
}

// writeMessage 是统一的写出口，负责 Content-Type、状态码与编码。
func writeMessage(w http.ResponseWriter, r *http.Request, status int, m message) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(m); err != nil {
		logger.Warn("Failed to write HTTP %d response in %s: %v.", status, reqSource(r), err)
	}
}

// replyOK 返回 200 + ok=true。
func replyOK(w http.ResponseWriter, r *http.Request, payload any) {
	writeMessage(w, r, http.StatusOK, newMessage(true, payload))
}

// replyErr 返回指定状态码 + ok=false，msg 是错误描述字符串。
func replyErr(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	writeMessage(w, r, status, newMessage(false, errMsg))
}
