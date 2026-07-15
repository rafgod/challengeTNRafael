package main

import (
	"log"
	"net/http"
	"os"

	"github.com/rafgod/challengeTNRafael/internal/di"
)

func main() {
	addr := ":8090"
	if port := os.Getenv("PORT"); port != "" {
		addr = ":" + port
	}

	container := di.New()
	log.Printf("challengeTNRafael API listening on %s", addr)
	if err := http.ListenAndServe(addr, container.Handler.Routes()); err != nil {
		log.Fatal(err)
	}
}
