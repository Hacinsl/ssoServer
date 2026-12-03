package main

import (
	"net/http"

	"github.com/Hacinsl/ssoServer/handlers"
)

var mux = http.NewServeMux()

func init() {
	mux.HandleFunc("/register", handlers.Register)
	mux.HandleFunc("/tgc", handlers.Tgc)
	mux.HandleFunc("/tgcWithCheck", handlers.TgcWithCheck)
}
