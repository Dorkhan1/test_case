package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"shopgame/internal/api"
	"shopgame/internal/game"
	"shopgame/web"
)

func main() {
	addr := flag.String("addr", envOr("ADDR", ":8080"), "адрес HTTP-сервера")
	dbPath := flag.String("db", envOr("DB_PATH", "data/game.db"), "файл SQLite с сохранением игры")
	flag.Parse()

	if err := os.MkdirAll(filepath.Dir(*dbPath), 0o755); err != nil {
		log.Fatal(err)
	}
	db, err := game.OpenDB(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	eng, err := game.NewEngine(db)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Игра «От ларька до торговой сети»: http://localhost%s  (сохранение: %s)", *addr, *dbPath)
	log.Fatal(http.ListenAndServe(*addr, api.New(eng, web.Dist())))
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
