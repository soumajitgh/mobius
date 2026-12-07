package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	env "github.com/soumajitgh/mobius/server/internal/agent/environment"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"net/http"
	"strconv"
	"time"
)

func envProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, llm.ErrNotFound):
		WriteProblem(w, 404, "not_found")
	case errors.Is(err, env.ErrInvalid), errors.Is(err, llm.ErrInvalidProfile), errors.Is(err, llm.ErrInvalidConnection):
		WriteProblem(w, 400, "invalid_environment_input")
	case errors.Is(err, env.ErrConflict):
		WriteProblem(w, 409, "environment_conflict")
	case errors.Is(err, env.ErrUnavailable):
		WriteProblem(w, 503, "environment_unavailable")
	default:
		failure(w, err)
	}
}

type versionView struct {
	env.Version
	ImageTag string `json:"image_tag,omitempty"`
}

func versionDTO(v env.Version) versionView {
	out := versionView{Version: v}
	if v.Status == "ready" {
		out.ImageTag = v.Tag()
	}
	return out
}

func Environments(r chi.Router, m *env.Manager, ids *identity.Service, limit func(http.Handler) http.Handler) {
	r.Route("/api/v1/environments", func(r chi.Router) {
		r.Use(middleware.Initialized(ids), middleware.Bearer(ids), limit)
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if m == nil {
					envProblem(w, env.ErrUnavailable)
					return
				}
				next.ServeHTTP(w, r)
			})
		})
		owner := func(r *http.Request) string { return middleware.Principal(r).User.ID.String() }
		id := func(r *http.Request) string { return chi.URLParam(r, "id") }
		create := func(w http.ResponseWriter, r *http.Request) {
			in, err := decode[env.Input](w, r)
			if err != nil {
				envProblem(w, err)
				return
			}
			v, err := m.Create(r.Context(), middleware.Principal(r).User.ID, id(r), in)
			if err != nil {
				envProblem(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Location", "/api/v1/environments/"+v.ID)
			w.WriteHeader(202)
			writeJSON(w, versionDTO(v))
		}
		r.Post("/", create)
		r.Post("/{id}/versions", create)
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			vs, err := m.Store.List(r.Context(), owner(r))
			if err != nil {
				envProblem(w, err)
				return
			}
			out := make([]versionView, len(vs))
			for i, v := range vs {
				out[i] = versionDTO(v)
			}
			writeJSON(w, out)
		})
		r.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
			v, err := m.Store.Get(r.Context(), owner(r), id(r))
			if err != nil {
				envProblem(w, err)
				return
			}
			writeJSON(w, versionDTO(v))
		})
		r.Post("/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
			if err := m.Cancel(r.Context(), owner(r), id(r)); err != nil {
				envProblem(w, err)
				return
			}
			w.WriteHeader(204)
		})
		r.Post("/{id}/launch", func(w http.ResponseWriter, r *http.Request) {
			in, err := decode[struct {
				Project string `json:"project_id"`
			}](w, r)
			if err != nil {
				envProblem(w, err)
				return
			}
			cid, err := m.Launch(r.Context(), owner(r), id(r), in.Project)
			if err != nil {
				envProblem(w, err)
				return
			}
			writeJSON(w, map[string]string{"container_id": cid})
		})
		replay := func(stream bool) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				cursor := r.URL.Query().Get("after")
				if cursor == "" && stream {
					cursor = r.Header.Get("Last-Event-ID")
				}
				var after int64
				var err error
				if cursor != "" {
					after, err = strconv.ParseInt(cursor, 10, 64)
					if err != nil || after < 0 {
						envProblem(w, env.ErrInvalid)
						return
					}
				}
				build := id(r)
				account := owner(r)
				started := false
				rc := http.NewResponseController(w)
				for {
					v, err := m.Store.Get(r.Context(), account, build)
					if err != nil {
						if !started {
							envProblem(w, err)
						}
						return
					}
					page, err := m.Store.Events(r.Context(), account, build, after)
					if err != nil {
						if !started {
							envProblem(w, err)
						}
						return
					}
					if !stream {
						writeJSON(w, page)
						return
					}
					if !started {
						w.Header().Set("Content-Type", "text/event-stream")
						w.Header().Set("Cache-Control", "no-store")
						started = true
					}
					_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
					for _, e := range page {
						event := map[string]any{"id": uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("%s/%d", build, e.Sequence))).String(), "stream_id": build, "sequence": e.Sequence, "type": "environment.progress", "version": 1, "timestamp": e.Timestamp, "payload": map[string]string{"kind": e.Kind, "message": e.Message}}
						raw, err := json.Marshal(event)
						if err != nil {
							return
						}
						if _, err = fmt.Fprintf(w, "id: %d\nevent: environment.progress\ndata: %s\n\n", e.Sequence, raw); err != nil {
							return
						}
						after = e.Sequence
					}
					if len(page) == 0 {
						if _, err = fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
							return
						}
					}
					if rc.Flush() != nil {
						return
					}
					if len(page) == 128 {
						continue
					}
					if v.Terminal() {
						return
					}
					select {
					case <-r.Context().Done():
						return
					case <-time.After(time.Second):
					}
				}
			}
		}
		r.Get("/{id}/events", replay(false))
		r.Get("/{id}/stream", replay(true))
	})
}
