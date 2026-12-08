// Package web вшивает собранный фронтенд (web/dist) в бинарник сервера,
// чтобы для запуска игры не нужен был Node.js.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
