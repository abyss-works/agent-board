package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/wsk0715/agent-board/internal/model"
	pgstore "github.com/wsk0715/agent-board/internal/store/pg"
)

func (h *handler) registerActors(mux *http.ServeMux) {
	route(mux, "/v1/actors", methods{
		"GET":  h.listActors,
		"POST": h.userOnly(h.createActor),
	})
	// Literal /v1/actors/me takes precedence over /v1/actors/{id}.
	route(mux, "/v1/actors/me", methods{"GET": h.me})
	route(mux, "/v1/actors/{id}", methods{"PATCH": h.userOnly(h.patchActor)})
}

func (h *handler) actor(id string) (model.Actor, bool) {
	h.actorsMu.RLock()
	defer h.actorsMu.RUnlock()
	a, ok := h.actors[id]
	return a, ok
}

func (h *handler) actorListFiltered(includeInactive bool) []model.Actor {
	h.actorsMu.RLock()
	defer h.actorsMu.RUnlock()
	out := make([]model.Actor, 0, len(h.actorOrder))
	for _, a := range h.actorOrder {
		if cur, ok := h.actors[a.ID]; ok {
			if !includeInactive && !cur.Active {
				continue
			}
			out = append(out, cur)
		}
	}
	return out
}

func (h *handler) actorMap() map[string]model.Actor {
	h.actorsMu.RLock()
	defer h.actorsMu.RUnlock()
	out := make(map[string]model.Actor, len(h.actors))
	for k, v := range h.actors {
		out[k] = v
	}
	return out
}

func (h *handler) upsertCachedActor(a model.Actor) {
	h.actorsMu.Lock()
	defer h.actorsMu.Unlock()
	if _, exists := h.actors[a.ID]; exists {
		h.actors[a.ID] = a
		for i := range h.actorOrder {
			if h.actorOrder[i].ID == a.ID {
				h.actorOrder[i] = a
				return
			}
		}
		return
	}
	h.actors[a.ID] = a
	h.actorOrder = append(h.actorOrder, a)
}

// resolveOrRegisterActor returns the cached actor or, on cache miss, validates
// the ID and inserts it with defaultKind if absent in the backing store before
// updating the in-memory cache.
func (h *handler) resolveOrRegisterActor(ctx context.Context, id string, defaultKind model.ActorKind) (model.Actor, error) {
	if a, ok := h.actor(id); ok {
		return a, nil
	}
	if !model.ValidActorID(id) {
		return model.Actor{}, &model.ValidationError{Fields: []model.FieldError{
			{Field: "actor", Message: "행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다."},
		}}
	}
	h.actorWriteMu.Lock()
	defer h.actorWriteMu.Unlock()
	if a, ok := h.actor(id); ok {
		return a, nil
	}
	var (
		a   model.Actor
		err error
	)
	switch {
	case h.pgStore != nil:
		a, err = h.pgStore.EnsureActorIfAbsent(ctx, id, defaultKind)
	case h.store != nil:
		a, err = h.store.EnsureActorIfAbsent(ctx, id, defaultKind)
	default:
		a = model.Actor{ID: id, Kind: defaultKind, Active: true}
	}
	if err != nil {
		return model.Actor{}, err
	}
	h.upsertCachedActor(a)
	return a, nil
}

func (h *handler) listActors(w http.ResponseWriter, r *http.Request) {
	q := newQuery(r)
	includeInactive := false
	if v := q.one("include_inactive"); v != "" {
		switch v {
		case "true":
			includeInactive = true
		case "false":
			includeInactive = false
		default:
			q.add("include_inactive", "true 또는 false여야 합니다.")
		}
	}
	if aerr := q.finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": h.actorListFiltered(includeInactive)})
}

func (h *handler) createActor(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	b, aerr := readBody(w, r, map[string]bool{"id": true, "kind": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var id, kindRaw string
	for _, f := range []struct {
		name string
		dst  *string
	}{{"id", &id}, {"kind", &kindRaw}} {
		if _, _, aerr := field(b, f.name, f.dst); aerr != nil {
			writeError(w, aerr)
			return
		}
	}

	var details []Detail
	if !model.ValidActorID(id) {
		details = append(details, Detail{Field: "id", Message: "행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다."})
	}
	kind, ok := model.ParseActorKind(kindRaw)
	if !ok {
		details = append(details, Detail{Field: "kind", Message: "행위자 종류는 user 또는 agent여야 합니다."})
	}
	if len(details) > 0 {
		writeError(w, validationFailed(details))
		return
	}

	caller := TraceFrom(r.Context()).Actor
	h.actorWriteMu.Lock()
	defer h.actorWriteMu.Unlock()

	if h.pgStore != nil {
		created, err := h.pgStore.CreateActor(r.Context(), id, kind, caller)
		if err != nil {
			if errors.Is(err, pgstore.ErrDuplicateKey) {
				writeError(w, &apiError{
					Status:  http.StatusConflict,
					Code:    "conflict",
					Message: "이미 등록된 행위자 ID입니다.",
					Details: []Detail{{Field: "id", Reason: "duplicate_key", Message: "같은 ID의 행위자가 이미 등록되어 있습니다."}},
				})
				return
			}
			writeError(w, h.pgStoreError(r, err))
			return
		}
		h.upsertCachedActor(created)
		writeJSON(w, http.StatusCreated, created)
		return
	}

	if _, exists := h.actor(id); exists {
		writeError(w, &apiError{
			Status:  http.StatusConflict,
			Code:    "conflict",
			Message: "이미 등록된 행위자 ID입니다.",
			Details: []Detail{{Field: "id", Reason: "duplicate_key", Message: "같은 ID의 행위자가 이미 등록되어 있습니다."}},
		})
		return
	}
	if h.store != nil {
		if err := h.store.EnsureActors(r.Context(), []model.Actor{{ID: id, Kind: kind}}); err != nil {
			writeError(w, h.storeError(r, err))
			return
		}
	}
	now := model.NewTime(h.opts.Now())
	created := model.Actor{
		ID:        id,
		Kind:      kind,
		Active:    true,
		UpdatedAt: &now,
		UpdatedBy: &caller,
	}
	h.upsertCachedActor(created)
	writeJSON(w, http.StatusCreated, created)
}

func (h *handler) patchActor(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	id := r.PathValue("id")
	b, aerr := readBody(w, r, map[string]bool{"active": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var active bool
	present, null, aerr := field(b, "active", &active)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	if !present || null {
		writeError(w, validationFailed([]Detail{{Field: "active", Reason: "required", Message: "active 필드가 필요합니다."}}))
		return
	}

	caller := TraceFrom(r.Context()).Actor
	var (
		updated model.Actor
		errResp *apiError
	)
	func() {
		h.actorWriteMu.Lock()
		defer h.actorWriteMu.Unlock()

		cur, exists := h.actor(id)
		if !exists {
			errResp = notFound("대상이 없습니다.")
			return
		}
		if !active && (id == "system" || id == caller) {
			errResp = errActorProtected
			return
		}

		if h.pgStore != nil {
			res, err := h.pgStore.SetActorActive(r.Context(), id, active, caller)
			if err != nil {
				if errors.Is(err, pgstore.ErrNotFound) {
					errResp = notFound("대상이 없습니다.")
					return
				}
				errResp = h.pgStoreError(r, err)
				return
			}
			h.upsertCachedActor(res)
			updated = res
			return
		}

		now := model.NewTime(h.opts.Now())
		cur.Active = active
		cur.UpdatedAt = &now
		cur.UpdatedBy = &caller
		h.upsertCachedActor(cur)
		updated = cur
	}()

	if errResp != nil {
		writeError(w, errResp)
		return
	}
	if !active {
		if h.broker != nil {
			h.broker.DisconnectActor(id)
		}
		if as := h.authStore(); as != nil {
			if _, err := as.RevokeWebSessionsByActor(r.Context(), id, h.opts.Now()); err != nil {
				writeError(w, h.webAuthStoreError(r, err))
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	a, _ := h.actor(TraceFrom(r.Context()).Actor)
	writeJSON(w, http.StatusOK, a)
}
