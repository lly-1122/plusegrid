package host

import (
	"errors"
	"net/http"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

// DatabasesSummary aggregates top-level KPI metrics across all monitored database / oGRAC instances.
type DatabasesSummary struct {
	Total           int     `json:"total"`
	Up              int     `json:"up"`
	Degraded        int     `json:"degraded"`
	Down            int     `json:"down"`
	Pending         int     `json:"pending"`
	OGRACCount      int     `json:"ograc_count"`
	SessionsTotal   int     `json:"sessions_total"`
	SessionsActive  int     `json:"sessions_active"`
	TotalTPS        float64 `json:"total_tps"`
	AvgCacheHitPct  float64 `json:"avg_cache_hit_pct"`
	ParamDriftTotal int     `json:"param_drift_total"`
	ReadOnlyCount   int     `json:"read_only_count"`
}

// DatabaseListItem pairs a sanitized HostOverview with its database health summary for /api/v1/databases.
type DatabaseListItem struct {
	Host     store.HostOverview `json:"host"`
	Database *store.DBSummary   `json:"database,omitempty"`
}

// HandleListDatabases serves GET /api/v1/databases.
func (h *Handler) HandleListDatabases(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListHostOverviews(r.Context(), time.Now(), h.cfg.OfflineAfter)
	if err != nil {
		h.logger.Error("list databases failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list databases"})
		return
	}

	var sum DatabasesSummary
	out := make([]DatabaseListItem, 0, len(items))
	var cacheHitSum float64
	var cacheHitCount int

	for _, ov := range items {
		if !ov.Config.DBEnabled && ov.Database == nil {
			continue
		}
		san := ov.SanitizedForAPI()
		db := san.Database
		sum.Total++

		if san.Status == "offline" {
			sum.Down++
		} else if db == nil || san.Status == "pending" {
			sum.Pending++
		} else {
			switch db.Status {
			case store.DBStatusUp:
				sum.Up++
			case store.DBStatusDegraded:
				sum.Degraded++
			case store.DBStatusDown:
				sum.Down++
			default:
				sum.Pending++
			}
		}

		if db != nil {
			if db.HasOGRAC {
				sum.OGRACCount++
			}
			if san.Status == "online" && db.Status != store.DBStatusDown {
				sum.SessionsTotal += db.SessionsTotal
				sum.SessionsActive += db.SessionsActive
				sum.TotalTPS += db.TPSCommit
				if db.CacheHitPct > 0 {
					cacheHitSum += db.CacheHitPct
					cacheHitCount++
				}
			}
			sum.ParamDriftTotal += db.ParamDriftCount
			if db.ReadOnly || db.DiskReadOnlyTrig {
				sum.ReadOnlyCount++
			}
		}

		out = append(out, DatabaseListItem{
			Host:     san,
			Database: db,
		})
	}

	sum.TotalTPS = round1(sum.TotalTPS)
	if cacheHitCount > 0 {
		sum.AvgCacheHitPct = round1(cacheHitSum / float64(cacheHitCount))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary":   sum,
		"databases": out,
	})
}

// HandleGetDatabase serves GET /api/v1/databases/{id}.
func (h *Handler) HandleGetDatabase(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ov, err := h.store.GetHostOverview(r.Context(), id, time.Now(), h.cfg.OfflineAfter)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "database host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load database host"})
		return
	}

	snap, err := h.store.GetDBSnapshot(r.Context(), id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load database snapshot"})
		return
	}
	changes, err := h.store.ListDBParamChanges(r.Context(), id, 60)
	if err != nil || changes == nil {
		changes = []store.DBParamChange{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"host":          ov.SanitizedForAPI(),
		"snapshot":      snap,
		"param_changes": changes,
	})
}

// HandleDatabaseMetrics serves GET /api/v1/databases/{id}/metrics.
func (h *Handler) HandleDatabaseMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.store.GetHostByID(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "database host not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database error"})
		return
	}
	fromTS, toTS := parseTimeRange(r)
	pts, err := h.store.QueryDBMetricsSeries(r.Context(), id, fromTS, toTS)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to query database metrics"})
		return
	}
	if pts == nil {
		pts = []store.DBMetricPoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host_id": id,
		"from":    fromTS,
		"to":      toTS,
		"points":  pts,
	})
}
