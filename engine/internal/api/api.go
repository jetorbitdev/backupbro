// Package api exposes the engine over HTTP as described in docs/ENGINE-API.md.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"backupbro/engine/internal/engine"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/restore"
)

type server struct {
	e *engine.Engine
}

// New returns the HTTP handler. Every request must carry X-Engine-Token.
func New(e *engine.Engine, token string) http.Handler {
	s := &server{e: e}
	mux := http.NewServeMux()
	h := func(pattern string, fn func(w http.ResponseWriter, r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, s.wrap(fn))
	}

	h("GET /v1/health", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Health(), nil })
	h("GET /v1/state", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.State() })
	h("GET /v1/settings", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Settings(), nil })
	h("PUT /v1/settings", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in model.Settings
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.UpdateSettings(in)
	})
	h("GET /v1/overview", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Overview(r.Context()) })

	// Destinations
	h("GET /v1/destinations", func(w http.ResponseWriter, r *http.Request) (any, error) {
		ds, err := e.Destinations()
		return map[string]any{"destinations": ds}, err
	})
	h("GET /v1/destinations/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.Destination(r.PathValue("id"))
	})
	h("POST /v1/destinations/test", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.DestinationInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.TestDestination(r.Context(), in)
	})
	h("POST /v1/cloudflare/r2/inspect", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.CFInspectInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.CloudflareInspect(r.Context(), in)
	})
	h("POST /v1/cloudflare/r2/setup", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.CFSetupInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.CloudflareSetup(r.Context(), in)
	})
	h("POST /v1/gdrive/auth/start", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.GDriveStartInput
		if err := decodeOptional(r, &in); err != nil {
			return nil, err
		}
		return e.GDriveAuthStart(r.Context(), in)
	})
	h("POST /v1/gdrive/auth/finish", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.GDriveFinishInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.GDriveAuthFinish(r.Context(), in)
	})
	h("POST /v1/destinations", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.DestinationInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		d, err := e.CreateDestination(r.Context(), in)
		return created(d, err)
	})
	h("PUT /v1/destinations/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.DestinationInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.UpdateDestination(r.Context(), r.PathValue("id"), in)
	})
	h("DELETE /v1/destinations/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return noContent(e.DeleteDestination(r.PathValue("id")))
	})
	h("POST /v1/destinations/{id}/check", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.CheckDestination(r.Context(), r.PathValue("id"))
	})
	h("POST /v1/destinations/{id}/verify", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := e.VerifyDestination(r.PathValue("id"))
		return accepted("taskId", id, err)
	})
	h("POST /v1/destinations/{id}/restore-test", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := e.RestoreTest(r.PathValue("id"))
		return accepted("taskId", id, err)
	})

	// Jobs
	h("GET /v1/jobs", func(w http.ResponseWriter, r *http.Request) (any, error) {
		js, err := e.Jobs()
		return map[string]any{"jobs": js}, err
	})
	h("GET /v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Job(r.PathValue("id")) })
	h("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.JobInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		j, err := e.CreateJob(in)
		return created(j, err)
	})
	h("PUT /v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.JobInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.UpdateJob(r.PathValue("id"), in)
	})
	h("DELETE /v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return noContent(e.DeleteJob(r.PathValue("id")))
	})
	h("POST /v1/jobs/{id}/run", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := e.RunJob(r.PathValue("id"), "manual")
		return accepted("runId", id, err)
	})
	h("GET /v1/jobs/{id}/points", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var before time.Time
		if b := r.URL.Query().Get("before"); b != "" {
			t, err := time.Parse(time.RFC3339, b)
			if err != nil {
				return nil, &engine.Error{Status: 400, Code: "invalid_request", Msg: "Parameter before harus RFC 3339"}
			}
			before = t
		}
		return e.JobPoints(r.Context(), r.PathValue("id"), intParam(r, "limit", 50), before)
	})
	h("GET /v1/templates", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"templates": e.Templates()}, nil
	})
	h("GET /v1/discover", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Discover(), nil })
	h("POST /v1/databases/test", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.DatabaseTestInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.TestDatabase(r.Context(), in), nil
	})

	// Runs
	h("GET /v1/runs", func(w http.ResponseWriter, r *http.Request) (any, error) {
		runs, err := e.Store().ListRuns(r.URL.Query().Get("jobId"), intParam(r, "limit", 50))
		return map[string]any{"runs": runs}, err
	})
	h("GET /v1/runs/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Run(r.PathValue("id")) })

	// Snapshots & restore
	h("GET /v1/snapshots/{dest}/{snap}/ls", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.Ls(r.Context(), r.PathValue("dest"), r.PathValue("snap"), r.URL.Query().Get("path"))
	})
	h("GET /v1/snapshots/{dest}/{snap}/find", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.Find(r.Context(), r.PathValue("dest"), r.PathValue("snap"), r.URL.Query().Get("q"))
	})
	h("POST /v1/restore", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in restore.Request
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		id, err := e.Restore(in)
		return accepted("taskId", id, err)
	})
	h("GET /v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Task(r.PathValue("id")) })
	h("GET /v1/tasks", func(w http.ResponseWriter, r *http.Request) (any, error) {
		ts, err := e.Tasks(intParam(r, "limit", 20))
		return map[string]any{"tasks": ts}, err
	})

	// Recovery kit & recover
	h("GET /v1/recovery-kit", func(w http.ResponseWriter, r *http.Request) (any, error) {
		q := r.URL.Query()
		return e.RecoveryKit(q.Get("destinationId"), q.Get("includeCredentials") == "true")
	})
	h("POST /v1/recovery-kit/confirm", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.ConfirmRecoveryKit() })
	h("POST /v1/recovery-kit/email", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			IncludeCredentials bool `json:"includeCredentials"`
		}
		if err := decodeOptional(r, &in); err != nil {
			return nil, err
		}
		if err := e.EmailRecoveryKit(r.Context(), in.IncludeCredentials); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
	h("POST /v1/recover/parse", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.RecoverInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.RecoverParse(in)
	})
	h("POST /v1/recover/open", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.RecoverInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.RecoverOpen(r.Context(), in)
	})
	h("POST /v1/recover/import", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.RecoverInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.RecoverImport(r.Context(), in)
	})

	// Notifications
	h("GET /v1/notifications", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Notifications() })
	h("PUT /v1/notifications", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in engine.NotificationsInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return e.UpdateNotifications(in)
	})
	h("POST /v1/notifications/test", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Channel string `json:"channel"`
		}
		if err := decodeOptional(r, &in); err != nil {
			return nil, err
		}
		res, err := e.TestNotifications(r.Context(), in.Channel)
		return map[string]any{"results": res}, err
	})

	h("GET /v1/logs", func(w http.ResponseWriter, r *http.Request) (any, error) {
		text := ""
		if e.Ring != nil {
			text = e.Ring.Tail(intParam(r, "lines", 500))
		}
		return map[string]any{"text": text}, nil
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Endpoint tidak ditemukan", "code": "not_found"})
	})
	return auth(token, mux)
}

func auth(token string, next http.Handler) http.Handler {
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("X-Engine-Token"))
		if len(want) == 0 || subtle.ConstantTimeCompare(got, want) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Token engine tidak cocok", "code": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

type status struct {
	code int
	body any
}

func created(v any, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return status{http.StatusCreated, v}, nil
}

func accepted(key, id string, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return status{http.StatusAccepted, map[string]string{key: id}}, nil
}

func noContent(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return status{http.StatusNoContent, nil}, nil
}

func (s *server) wrap(fn func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				slog.Error("panic di handler", "path", r.URL.Path, "panic", p)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Terjadi kesalahan di engine", "code": "internal"})
			}
		}()
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		v, err := fn(w, r)
		if err != nil {
			var ee *engine.Error
			if errors.As(err, &ee) {
				writeJSON(w, ee.Status, map[string]string{"error": ee.Msg, "code": ee.Code})
				return
			}
			slog.Error("request gagal", "method", r.Method, "path", r.URL.Path, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Terjadi kesalahan di engine: " + err.Error(), "code": "internal"})
			return
		}
		if st, ok := v.(status); ok {
			if st.code == http.StatusNoContent {
				w.WriteHeader(st.code)
				return
			}
			writeJSON(w, st.code, st.body)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return &engine.Error{Status: 400, Code: "invalid_json", Msg: "Body JSON tidak valid: " + err.Error()}
	}
	return nil
}

func decodeOptional(r *http.Request, v any) error {
	err := json.NewDecoder(r.Body).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	return &engine.Error{Status: 400, Code: "invalid_json", Msg: "Body JSON tidak valid: " + err.Error()}
}

func intParam(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil && v > 0 {
		return v
	}
	return def
}
