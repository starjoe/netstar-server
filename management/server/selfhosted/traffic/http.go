package traffic

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	log "github.com/sirupsen/logrus"

	nbcontext "github.com/netbirdio/netbird/management/server/context"
	"github.com/netbirdio/netbird/management/server/permissions"
	"github.com/netbirdio/netbird/management/server/permissions/modules"
	"github.com/netbirdio/netbird/management/server/permissions/operations"
	"github.com/netbirdio/netbird/shared/auth"
	"github.com/netbirdio/netbird/shared/management/http/util"
)

// Register also advertises manual approval when the optional flow store is absent.
func Register(router *mux.Router, s *Store, pm permissions.Manager, localCapabilities func(context.Context, auth.UserAuth, map[string]any)) {
	router.HandleFunc("/selfhost/capabilities", func(w http.ResponseWriter, r *http.Request) {
		auth, err := nbcontext.GetUserAuthFromContext(r.Context())
		if err != nil {
			util.WriteErrorResponse("authentication required", 401, w)
			return
		}
		resp := map[string]any{"peer_approval": true, "traffic_events": s != nil, "local_password_reset": false}
		w.Header().Set("Cache-Control", "private, no-store")
		if localCapabilities != nil {
			localCapabilities(r.Context(), auth, resp)
		}
		if s != nil && s.sink != "" && s.account == auth.AccountId {
			resp["webhook_configured"] = true
			var enabled bool
			err = s.db.QueryRowContext(r.Context(), "SELECT streaming FROM preferences WHERE account=?", auth.AccountId).Scan(&enabled)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				util.WriteErrorResponse("flow storage unavailable", 503, w)
				return
			}
			resp["webhook_enabled"] = enabled
		}
		util.WriteJSONObject(r.Context(), w, resp)
	}).Methods("GET")
	if s == nil {
		return
	}
	router.HandleFunc("/events/network-traffic", func(w http.ResponseWriter, r *http.Request) {
		account, ok := authorize(w, r, pm, modules.Events, operations.Read)
		if !ok {
			return
		}
		s.list(w, r, account)
	}).Methods("GET")
	router.HandleFunc("/selfhost/traffic-stream", func(w http.ResponseWriter, r *http.Request) {
		account, ok := authorize(w, r, pm, modules.Settings, operations.Update)
		if !ok {
			return
		}
		if s.account != account || s.sink == "" {
			util.WriteErrorResponse("configure the webhook destination for this account", 409, w)
			return
		}
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil || req.Enabled == nil {
			util.WriteErrorResponse("enabled is required", 400, w)
			return
		}
		_, err := s.db.ExecContext(r.Context(), `INSERT INTO preferences(account,streaming,stream_since) VALUES(?,?,?)
 ON CONFLICT(account) DO UPDATE SET streaming=excluded.streaming,stream_since=excluded.stream_since
 WHERE preferences.streaming<>excluded.streaming`, account, *req.Enabled, time.Now().UnixMilli())
		if err != nil {
			util.WriteErrorResponse("flow storage unavailable", 503, w)
			return
		}
		util.WriteJSONObject(r.Context(), w, req)
	}).Methods("PUT")
}

func authorize(w http.ResponseWriter, r *http.Request, pm permissions.Manager, module modules.Module, op operations.Operation) (string, bool) {
	auth, err := nbcontext.GetUserAuthFromContext(r.Context())
	if err != nil {
		util.WriteErrorResponse("authentication required", 401, w)
		return "", false
	}
	ok, _, err := pm.ValidateUserPermissions(r.Context(), auth.AccountId, auth.UserId, module, op)
	if err != nil || !ok {
		util.WriteErrorResponse("permission denied", 403, w)
		return "", false
	}
	return auth.AccountId, true
}

func positive(q url.Values, key string, fallback, maximum int) (int, bool) {
	if q.Get(key) == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(q.Get(key))
	return n, err == nil && n > 0 && n <= maximum
}

func (s *Store) list(w http.ResponseWriter, r *http.Request, account string) {
	q := r.URL.Query()
	page, ok := positive(q, "page", 1, 1000000)
	size, sizeOK := positive(q, "page_size", 10, 500)
	if !ok || !sizeOK {
		util.WriteErrorResponse("invalid pagination", 400, w)
		return
	}
	clauses := []string{"account=?", "received>=?"}
	args := []any{account, time.Now().Add(-retention).UnixMilli()}
	for _, d := range []struct{ param, condition string }{{"start_date", "window_end>=?"}, {"end_date", "window_end<=?"}} {
		if raw := q.Get(d.param); raw != "" {
			t, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				util.WriteErrorResponse("invalid date", 400, w)
				return
			}
			clauses = append(clauses, d.condition)
			args = append(args, t.UnixMilli())
		}
	}
	for _, f := range []struct{ param, column string }{
		{"reporter_id", "reporter"}, {"source_id", "json_extract(body,'$.source.id')"},
		{"destination_id", "json_extract(body,'$.destination.id')"}, {"user_id", "json_extract(body,'$.user.id')"},
		{"direction", "json_extract(body,'$.direction')"}, {"protocol", "CAST(json_extract(body,'$.protocol') AS TEXT)"},
	} {
		if value := q.Get(f.param); value != "" {
			clauses = append(clauses, f.column+"=?")
			args = append(args, value)
		}
	}
	if outcome := q.Get("outcome"); outcome != "" {
		var counter string
		switch outcome {
		case "TYPE_START":
			counter = "num_of_starts"
		case "TYPE_END":
			counter = "num_of_ends"
		case "TYPE_DROP":
			counter = "num_of_drops"
		default:
			util.WriteErrorResponse("invalid event type", 400, w)
			return
		}
		clauses = append(clauses, "(json_extract(body,'$.events[0].type')=? OR json_extract(body,?)>0)")
		args = append(args, outcome, "$."+counter)
	}
	if term := q.Get("search"); term != "" {
		clauses = append(clauses, `instr(lower(json_extract(body,'$.source.address') || ' ' || json_extract(body,'$.destination.address') || ' ' ||
 json_extract(body,'$.source.name') || ' ' || json_extract(body,'$.destination.name') || ' ' || json_extract(body,'$.policy.name') || ' ' || reporter),lower(?))>0`)
		args = append(args, term)
	}
	// Only fixed predicates enter the SQL text. Filter values are bound below.
	where := "FROM events WHERE " + strings.Join(clauses, " AND ")
	countQuery := "SELECT count(*) " + where
	pageQuery := strings.Join([]string{"SELECT body", where, "ORDER BY window_end DESC,seq DESC LIMIT ? OFFSET ?"}, " ")
	tx, err := s.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		util.WriteErrorResponse("storage unavailable", 503, w)
		return
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			log.WithError(err).Warn("Failed to close traffic read transaction")
		}
	}()
	var total int
	if err = tx.QueryRowContext(r.Context(), countQuery, args...).Scan(&total); err != nil {
		util.WriteErrorResponse("query failed", 500, w)
		return
	}
	rows, err := tx.QueryContext(r.Context(), pageQuery, append(args, size, (page-1)*size)...)
	if err != nil {
		util.WriteErrorResponse("query failed", 500, w)
		return
	}
	defer rows.Close()
	data := make([]json.RawMessage, 0, size)
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			util.WriteErrorResponse("read failed", 500, w)
			return
		}
		data = append(data, json.RawMessage(raw))
	}
	if err = rows.Err(); err != nil {
		util.WriteErrorResponse("read failed", 500, w)
		return
	}
	util.WriteJSONObject(r.Context(), w, map[string]any{"page": page, "page_size": size, "total_pages": (total + size - 1) / size, "total_records": total, "data": data})
}
