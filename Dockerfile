FROM node:22-alpine AS web
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -o /shopgame ./cmd/server

FROM alpine:3.20
COPY --from=build /shopgame /shopgame
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/shopgame", "-db", "/data/game.db"]
