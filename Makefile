.PHONY: run build test frontend screenshots reset

# Запуск игры: http://localhost:8080 (фронтенд уже собран и вшит в бинарник)
run:
	go run ./cmd/server

build:
	go build -o bin/shopgame ./cmd/server

test:
	go test ./... -count=1

# Пересобрать фронтенд (нужен Node.js 18+) в web/dist
frontend:
	cd frontend && npm ci && npm run build

# Скриншоты и сквозная проверка сценария (нужен Google Chrome). Работает на отдельной БД.
screenshots:
	go build -o bin/shopgame ./cmd/server
	./bin/shopgame -addr :8099 -db /tmp/shopgame-demo.db & echo $$! > /tmp/shopgame-demo.pid; sleep 1
	cd frontend && node screenshots.mjs http://localhost:8099 ../docs/screenshots; kill `cat /tmp/shopgame-demo.pid`

# Удалить сохранение (новая игра при следующем запуске)
reset:
	rm -f data/game.db data/game.db-wal data/game.db-shm
