// Package api — HTTP-обёртка над движком игры. Бизнес-логики здесь нет:
// только разбор запроса, вызов метода Engine и ответ в JSON.
package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"shopgame/internal/game"
)

type Server struct {
	e *game.Engine
}

func New(e *game.Engine, static fs.FS) http.Handler {
	s := &Server{e: e}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("POST /api/game/new", s.newGame)

	mux.HandleFunc("POST /api/stores/{id}/order", s.order)
	mux.HandleFunc("POST /api/stores/{id}/sell", s.sell)
	mux.HandleFunc("POST /api/stores/{id}/price", s.price)
	mux.HandleFunc("POST /api/stores/{id}/withdraw", s.withdraw)
	mux.HandleFunc("POST /api/stores/{id}/deposit", s.deposit)
	mux.HandleFunc("POST /api/transfer", s.transfer)
	mux.HandleFunc("POST /api/upgrade", s.upgrade)
	mux.HandleFunc("POST /api/branches", s.openBranch)

	mux.HandleFunc("POST /api/sim/advance", s.advance)
	mux.HandleFunc("POST /api/sim/generate", s.generate)

	mux.HandleFunc("GET /api/operations", s.operations)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/report", s.report)
	mux.HandleFunc("GET /api/reconcile", s.reconcile)
	mux.HandleFunc("GET /api/stats/daily", s.daily)

	mux.HandleFunc("POST /api/rules", s.createRule)
	mux.HandleFunc("POST /api/rules/preview", s.previewRule)
	mux.HandleFunc("PUT /api/rules/{id}", s.updateRule)
	mux.HandleFunc("DELETE /api/rules/{id}", s.deleteRule)

	mux.HandleFunc("PUT /api/adaptation/config", s.adaptConfig)
	mux.HandleFunc("POST /api/adaptation/reset", s.adaptReset)
	mux.HandleFunc("GET /api/adaptation/history", s.adaptHistory)

	if static != nil {
		files := http.FileServer(http.FS(static))
		mux.Handle("/", files)
	}
	return logRequests(mux)
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var ue *game.UserError
	if errors.As(err, &ue) {
		code := http.StatusUnprocessableEntity
		switch {
		case errors.Is(err, game.ErrNotFound):
			code = http.StatusNotFound
		case errors.Is(err, game.ErrBadRequest):
			code = http.StatusBadRequest
		}
		kind := "error"
		switch {
		case errors.Is(err, game.ErrInsufficientFunds):
			kind = "insufficient_funds"
		case errors.Is(err, game.ErrInsufficientStock):
			kind = "insufficient_stock"
		}
		writeJSON(w, code, map[string]string{"error": ue.Msg, "kind": kind})
		return
	}
	log.Printf("internal error: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "внутренняя ошибка: " + err.Error()})
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return &game.UserError{Msg: "некорректный JSON: " + err.Error(), Kind: game.ErrBadRequest}
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, &game.UserError{Msg: "некорректный id", Kind: game.ErrBadRequest}
	}
	return id, nil
}

func qInt64(r *http.Request, name string) *int64 {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func qInt(r *http.Request, name string) int {
	n, _ := strconv.Atoi(r.URL.Query().Get(name))
	return n
}

// opResponse — ответ на действие игрока: id операции + свежее состояние,
// чтобы клиент сразу показал, как изменились остатки и деньги.
func (s *Server) opResponse(w http.ResponseWriter, opID int64, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := s.e.State()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"op_id": opID, "state": st})
}

// ---------- handlers ----------

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	st, err := s.e.State()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) newGame(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Seed int64 `json:"seed"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	json.NewDecoder(r.Body).Decode(&in)
	if in.Seed == 0 {
		in.Seed = time.Now().UnixNano() % 1_000_000 // seed не задан — случайная игра
	}
	s.opResponse(w, 0, s.e.NewGame(in.Seed))
}

type qtyIn struct {
	ProductID string `json:"product_id"`
	Qty       int64  `json:"qty"`
}

func (s *Server) order(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var in qtyIn
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	opID, err := s.e.Order(id, in.ProductID, in.Qty)
	s.opResponse(w, opID, err)
}

func (s *Server) sell(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var in qtyIn
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	opID, err := s.e.Sell(id, in.ProductID, in.Qty)
	s.opResponse(w, opID, err)
}

func (s *Server) price(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var in struct {
		ProductID string `json:"product_id"`
		Price     int64  `json:"price"`
	}
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	opID, err := s.e.SetPrice(id, in.ProductID, in.Price)
	s.opResponse(w, opID, err)
}

type amountIn struct {
	Amount int64 `json:"amount"`
}

func (s *Server) withdraw(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var in amountIn
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	opID, err := s.e.Withdraw(id, in.Amount)
	s.opResponse(w, opID, err)
}

func (s *Server) deposit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var in amountIn
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	opID, err := s.e.Deposit(id, in.Amount)
	s.opResponse(w, opID, err)
}

func (s *Server) transfer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From   int64 `json:"from"`
		To     int64 `json:"to"`
		Amount int64 `json:"amount"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.opResponse(w, 0, s.e.Transfer(in.From, in.To, in.Amount))
}

type branchIn struct {
	FromStore int64  `json:"from_store"`
	Name      string `json:"name"`
	Location  string `json:"location"`
}

func (s *Server) upgrade(w http.ResponseWriter, r *http.Request) {
	var in branchIn
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.opResponse(w, 0, s.e.Upgrade(in.Name, in.Location))
}

func (s *Server) openBranch(w http.ResponseWriter, r *http.Request) {
	var in branchIn
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.opResponse(w, 0, s.e.OpenBranch(in.FromStore, in.Name, in.Location))
}

func (s *Server) advance(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hours  int  `json:"hours"`
		Visits bool `json:"visits"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.e.Advance(in.Hours, in.Visits)
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := s.e.State()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "state": st})
}

func (s *Server) generate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Days int `json:"days"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.e.Generate(in.Days)
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := s.e.State()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "state": st})
}

func (s *Server) operations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := game.OpFilter{
		StoreID:   qInt64(r, "store"),
		Source:    q.Get("source"),
		ProductID: q.Get("product"),
		RuleID:    qInt64(r, "rule"),
		DayFrom:   qInt(r, "day_from"),
		DayTo:     qInt(r, "day_to"),
		Query:     q.Get("q"),
		Limit:     qInt(r, "limit"),
		Offset:    qInt(r, "offset"),
	}
	if t := q.Get("type"); t != "" {
		f.Types = strings.Split(t, ",")
	}
	page, err := s.e.Operations(f)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	var kinds []string
	if k := r.URL.Query().Get("kind"); k != "" {
		kinds = strings.Split(k, ",")
	}
	after := int64(0)
	if a := qInt64(r, "after"); a != nil {
		after = *a
	}
	ev, err := s.e.Events(after, kinds, qInt(r, "limit"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	p, err := s.e.Report(qInt64(r, "store"), qInt(r, "from"), qInt(r, "to"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) reconcile(w http.ResponseWriter, r *http.Request) {
	c, err := s.e.Reconcile()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) daily(w http.ResponseWriter, r *http.Request) {
	d, err := s.e.DailyStats(qInt64(r, "store"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) {
	var in game.RuleInput
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	_, err := s.e.CreateRule(in)
	s.opResponse(w, 0, err)
}

func (s *Server) previewRule(w http.ResponseWriter, r *http.Request) {
	var in game.RuleInput
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	p, err := s.e.PreviewRule(in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) updateRule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var in game.RuleInput
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.opResponse(w, 0, s.e.UpdateRule(id, in))
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.opResponse(w, 0, s.e.DeleteRule(id))
}

func (s *Server) adaptConfig(w http.ResponseWriter, r *http.Request) {
	var in game.AdaptConfig
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.opResponse(w, 0, s.e.SetAdaptConfig(in))
}

func (s *Server) adaptReset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		WithConfig bool `json:"with_config"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	s.opResponse(w, 0, s.e.ResetAdaptation(in.WithConfig))
}

func (s *Server) adaptHistory(w http.ResponseWriter, r *http.Request) {
	sid := qInt64(r, "store")
	if sid == nil {
		writeErr(w, &game.UserError{Msg: "store обязателен", Kind: game.ErrBadRequest})
		return
	}
	h, err := s.e.AdaptationHistory(*sid, r.URL.Query().Get("product"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet {
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		h.ServeHTTP(w, r)
	})
}
