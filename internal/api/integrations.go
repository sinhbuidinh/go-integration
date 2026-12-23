package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type Integration struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Provider string    `json:"provider"`
	Status   string    `json:"status"`
	Created  time.Time `json:"created_at"`
	Updated  time.Time `json:"updated_at"`
}

const integrationFields = "id,name,provider,status,created_at,updated_at"

func sendIntegration(w http.ResponseWriter, row pgx.Row, code int) {
	var i Integration
	if err := row.Scan(&i.ID, &i.Name, &i.Provider, &i.Status, &i.Created, &i.Updated); err != nil {
		dbError(w, err)
		return
	}
	respond(w, code, i)
}

func (s server) save(w http.ResponseWriter, r *http.Request) {
	raw := body(w, r)
	if raw == nil {
		return
	}
	var in struct {
		Name     string `json:"name"`
		Provider string `json:"provider"`
		Secret   string `json:"webhook_secret"`
		Status   string `json:"status"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || !valid(in.Name) || !valid(in.Provider) || !valid(in.Secret) || len(in.Secret) < 16 || (in.Status != "" && in.Status != "active" && in.Status != "disabled") {
		fail(w, 400, "invalid integration")
		return
	}
	if in.Status == "" {
		in.Status = "active"
	}
	sealed := s.box.Seal(nil, nil, []byte(in.Secret), nil)
	if r.Method == "POST" {
		sendIntegration(w, s.db.QueryRow(r.Context(), "INSERT INTO integrations(name,provider,status,webhook_secret) VALUES($1,$2,$3,$4) RETURNING "+integrationFields, in.Name, in.Provider, in.Status, sealed), 201)
		return
	}
	n, ok := id(w, r)
	if !ok {
		return
	}
	sendIntegration(w, s.db.QueryRow(r.Context(), "UPDATE integrations SET name=$1,provider=$2,status=$3,webhook_secret=$4,updated_at=now() WHERE id=$5 RETURNING "+integrationFields, in.Name, in.Provider, in.Status, sealed, n), 200)
}

func (s server) getIntegration(w http.ResponseWriter, r *http.Request) {
	n, ok := id(w, r)
	if !ok {
		return
	}
	sendIntegration(w, s.db.QueryRow(r.Context(), "SELECT "+integrationFields+" FROM integrations WHERE id=$1", n), 200)
}

func (s server) remove(w http.ResponseWriter, r *http.Request) {
	n, ok := id(w, r)
	if !ok {
		return
	}
	tag, err := s.db.Exec(r.Context(), "DELETE FROM integrations WHERE id=$1", n)
	if err != nil {
		dbError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		dbError(w, pgx.ErrNoRows)
		return
	}
	w.WriteHeader(204)
}

func (s server) listIntegrations(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), "SELECT "+integrationFields+" FROM integrations ORDER BY id")
	if err != nil {
		dbError(w, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Integration])
	if err != nil {
		dbError(w, err)
		return
	}
	respond(w, 200, items)
}
