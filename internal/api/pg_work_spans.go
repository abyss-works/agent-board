package api

import (
	"fmt"
	"net/http"
	"strconv"

	pgstore "github.com/wsk0715/agent-board/internal/store/pg"
)

var errWorkSpanPostgresRequired = &apiError{
	Status:  http.StatusNotImplemented,
	Code:    "not_implemented",
	Message: "작업 구간 API는 PostgreSQL 저장소에서만 지원합니다.",
	Details: []Detail{{Reason: "postgres_required", Message: "PostgreSQL 백엔드가 필요합니다."}},
}

func (h *handler) workSpanNotImplemented(w http.ResponseWriter, _ *http.Request) {
	writeError(w, errWorkSpanPostgresRequired)
}

func (h *handler) registerWorkSpansUnsupported(mux *http.ServeMux) {
	route(mux, "/v1/issues/{key}/spans", methods{"GET": h.workSpanNotImplemented, "POST": h.workSpanNotImplemented})
	route(mux, "/v1/spans/{id}", methods{"GET": h.workSpanNotImplemented, "PATCH": h.workSpanNotImplemented})
	route(mux, "/v1/spans/{id}/git", methods{"POST": h.workSpanNotImplemented})
	route(mux, "/v1/epics/{key}/spans", methods{"GET": h.workSpanNotImplemented})
	route(mux, "/v1/sessions/{actor}/{session}/spans", methods{"GET": h.workSpanNotImplemented})
	route(mux, "/v1/commits/{sha}", methods{"GET": h.workSpanNotImplemented})
}

func spanID(r *http.Request) (int64, *apiError) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, notFound("대상이 없습니다.")
	}
	return id, nil
}

func (h *handler) pgListIssueSpans(w http.ResponseWriter, r *http.Request) {
	q := newQuery(r)
	f := pgstore.WorkSpanFilter{Limit: q.limit(50, 200), Offset: q.offset()}
	if aerr := q.finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	items, total, err := h.pgStore.ListIssueSpans(r.Context(), r.PathValue("key"), f)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusOK, envelope(items, total, f.Limit, f.Offset))
}

func (h *handler) pgStartWorkSpan(w http.ResponseWriter, r *http.Request) {
	b, aerr := readOptionalBody(w, r, map[string]bool{
		"model": true, "parent_span_id": true, "summary": true,
	})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var in pgstore.StartWorkSpanInput
	if aerr := firstError(
		decodeOptional(b, "model", &in.Model),
		decodeOptional(b, "parent_span_id", &in.ParentSpanID),
		decodeOptional(b, "summary", &in.Summary),
	); aerr != nil {
		writeError(w, aerr)
		return
	}
	sp, err := h.pgStore.StartWorkSpan(r.Context(), TraceFrom(r.Context()), r.PathValue("key"), in)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/v1/spans/%d", sp.ID))
	writeJSON(w, http.StatusCreated, sp)
}

func (h *handler) pgGetWorkSpan(w http.ResponseWriter, r *http.Request) {
	id, aerr := spanID(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	sp, err := h.pgStore.GetWorkSpan(r.Context(), id)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusOK, sp)
}

func (h *handler) pgPatchWorkSpan(w http.ResponseWriter, r *http.Request) {
	id, aerr := spanID(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	b, aerr := readBody(w, r, map[string]bool{
		"outcome": true, "summary": true, "model": true,
	})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var patch pgstore.WorkSpanPatch
	var outcome string
	if p, n, err := field(b, "outcome", &outcome); err != nil {
		writeError(w, err)
		return
	} else if p {
		if n {
			writeError(w, validationFailed([]Detail{{Field: "outcome", Reason: "invalid_format", Message: "null일 수 없습니다."}}))
			return
		}
		patch.Outcome = &outcome
	}
	var summary string
	if p, n, err := field(b, "summary", &summary); err != nil {
		writeError(w, err)
		return
	} else if p {
		patch.Summary.Set = true
		if !n {
			patch.Summary.Value = &summary
		}
	}
	var modelName string
	if p, n, err := field(b, "model", &modelName); err != nil {
		writeError(w, err)
		return
	} else if p {
		patch.Model.Set = true
		if !n {
			patch.Model.Value = &modelName
		}
	}

	sp, err := h.pgStore.UpdateWorkSpan(r.Context(), TraceFrom(r.Context()), id, patch)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusOK, sp)
}

func (h *handler) pgRecordSpanGit(w http.ResponseWriter, r *http.Request) {
	id, aerr := spanID(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	b, aerr := readBody(w, r, map[string]bool{
		"kind": true, "repo_id": true, "branch": true,
		"base_sha": true, "head_sha": true, "integration_sha": true,
		"commit_count": true, "commits": true,
	})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var in pgstore.RecordSpanGitInput
	if aerr := firstError(
		decodeField(b, "kind", &in.Kind),
		decodeField(b, "repo_id", &in.RepoID),
		decodeField(b, "branch", &in.Branch),
		decodeField(b, "base_sha", &in.BaseSHA),
		decodeOptional(b, "head_sha", &in.HeadSHA),
		decodeOptional(b, "integration_sha", &in.IntegrationSHA),
		decodeOptional(b, "commit_count", &in.CommitCount),
	); aerr != nil {
		writeError(w, aerr)
		return
	}
	if p, n, err := field(b, "commits", &in.Commits); err != nil {
		writeError(w, err)
		return
	} else if p && n {
		in.Commits = nil
	}

	rng, err := h.pgStore.RecordSpanGit(r.Context(), TraceFrom(r.Context()), id, in)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusOK, rng)
}

func (h *handler) pgListEpicSpans(w http.ResponseWriter, r *http.Request) {
	q := newQuery(r)
	f := pgstore.WorkSpanFilter{Limit: q.limit(50, 200), Offset: q.offset()}
	if aerr := q.finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	items, total, err := h.pgStore.ListEpicSpans(r.Context(), r.PathValue("key"), f)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusOK, envelope(items, total, f.Limit, f.Offset))
}

func (h *handler) pgListSessionSpans(w http.ResponseWriter, r *http.Request) {
	q := newQuery(r)
	f := pgstore.WorkSpanFilter{Limit: q.limit(50, 200), Offset: q.offset()}
	if aerr := q.finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	items, total, err := h.pgStore.ListSessionSpans(r.Context(), r.PathValue("actor"), r.PathValue("session"), f)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusOK, envelope(items, total, f.Limit, f.Offset))
}

func (h *handler) pgLookupCommit(w http.ResponseWriter, r *http.Request) {
	q := newQuery(r)
	repo := q.one("repo")
	if aerr := q.finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	sha := r.PathValue("sha")
	items, err := h.pgStore.LookupCommit(r.Context(), sha, repo)
	if err != nil {
		writeError(w, h.pgStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sha":   sha,
		"items": items,
		"total": len(items),
	})
}
