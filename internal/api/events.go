package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"integration-hub/internal/obs"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Event struct {
	Correlation     string          `json:"correlation_id"`
	Attempt         int             `json:"attempt"`
	Reason          *string         `json:"dead_reason,omitempty"`
	Deliveries      json.RawMessage `json:"delivery_attempts,omitempty"`
	ID              int64           `json:"id"`
	IntegrationID   int64           `json:"integration_id"`
	ProviderEventID string          `json:"provider_event_id"`
	Type            string          `json:"event_type"`
	Status          string          `json:"status"`
	Received        time.Time       `json:"received_at"`
	Payload         json.RawMessage `json:"payload,omitempty"`
}

const eventFields = "id,integration_id,provider_event_id,event_type,status,received_at,correlation_id,attempt,dead_reason"

func verify(secret, raw []byte, signature string) bool {
	hexSig, ok := strings.CutPrefix(signature, "sha256=")
	if !ok || len(hexSig) != 64 {
		return false
	}
	sig, err := hex.DecodeString(hexSig)
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	return err == nil && hmac.Equal(mac.Sum(nil), sig)
}

func (s server) receive(w http.ResponseWriter, r *http.Request) {
	n, ok := id(w, r)
	if !ok {
		return
	}
	raw := body(w, r)
	if raw == nil {
		return
	}
	var in struct {
		ID   string          `json:"id"`
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || !valid(in.ID) || !valid(in.Type) || len(in.Data) == 0 || in.Data[0] != '{' {
		fail(w, 400, "invalid event")
		return
	}
	var sealed []byte
	ctx := r.Context()
	if err := s.db.QueryRow(ctx, "SELECT webhook_secret FROM integrations WHERE id=$1 AND status='active'", n).Scan(&sealed); err != nil {
		dbError(w, err)
		return
	}
	secret, err := s.box.Open(nil, nil, sealed, nil)
	if err != nil {
		dbError(w, err)
		return
	}
	if len(r.Header.Values("X-Signature")) != 1 || !verify(secret, raw, r.Header.Get("X-Signature")) {
		fail(w, 401, "invalid signature")
		return
	}
	// Recheck configuration at insertion in case the secret rotated during verification.
	row := s.db.QueryRow(ctx, `WITH saved AS (INSERT INTO events(integration_id,provider_event_id,event_type,payload,destination_id,correlation_id,traceparent)
 SELECT id,$2,$3,$4,destination_id,$6,$7 FROM integrations WHERE id=$1 AND webhook_secret=$5 AND status='active'
 RETURNING `+eventFields+`), queued AS (
 INSERT INTO outbox_messages(event_id) SELECT id FROM saved)
 SELECT * FROM saved`, n, in.ID, in.Type, raw, sealed, obs.ID(ctx), obs.Parent(ctx))
	var e Event
	if err := row.Scan(&e.ID, &e.IntegrationID, &e.ProviderEventID, &e.Type, &e.Status, &e.Received, &e.Correlation, &e.Attempt, &e.Reason); err != nil {
		dbError(w, err)
		return
	}
	obs.Accepted.Inc()
	obs.Logger(ctx, slog.Default()).Info("accepted", "event_id", e.ID)
	respond(w, 201, e)
}

func (s server) getEvent(w http.ResponseWriter, r *http.Request) {
	n, ok := id(w, r)
	if !ok {
		return
	}
	var e Event
	err := s.db.QueryRow(r.Context(), "SELECT "+eventFields+` ,payload,coalesce((SELECT jsonb_agg(to_jsonb(a)-'event_id' ORDER BY lease_version) FROM delivery_attempts a WHERE event_id=events.id),'[]') FROM events WHERE id=$1`, n).Scan(&e.ID, &e.IntegrationID, &e.ProviderEventID, &e.Type, &e.Status, &e.Received, &e.Correlation, &e.Attempt, &e.Reason, &e.Payload, &e.Deliveries)
	if err != nil {
		dbError(w, err)
		return
	}
	respond(w, 200, e)
}

func (s server) listEvents(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	limit, offset, integration := int64(20), int64(0), int64(0)
	bad := err != nil
	for k, v := range q {
		if len(v) != 1 || !valid(v[0]) {
			bad = true
			break
		}
		if k == "event_type" || k == "status" {
			continue
		}
		x, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil || x < 0 {
			bad = true
			break
		}
		switch k {
		case "limit":
			limit = x
		case "offset":
			offset = x
		case "integration_id":
			integration = x
			if x == 0 {
				bad = true
			}
		default:
			bad = true
		}
	}
	if bad || limit < 1 || limit > 100 {
		fail(w, 400, "invalid query")
		return
	}
	rows, err := s.db.Query(r.Context(), "SELECT "+eventFields+` FROM events
 WHERE ($1::bigint=0 OR integration_id=$1) AND ($2::text='' OR event_type=$2)
 AND ($3::text='' OR status=$3) ORDER BY id DESC LIMIT $4 OFFSET $5`, integration, q.Get("event_type"), q.Get("status"), limit, offset)
	if err != nil {
		dbError(w, err)
		return
	}
	defer rows.Close()
	items := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.IntegrationID, &e.ProviderEventID, &e.Type, &e.Status, &e.Received, &e.Correlation, &e.Attempt, &e.Reason); err != nil {
			dbError(w, err)
			return
		}
		items = append(items, e)
	}
	if rows.Err() != nil {
		dbError(w, rows.Err())
		return
	}
	respond(w, 200, items)
}
