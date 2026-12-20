package report

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

// Handler serves JSON report previews and downloadable HTML/Markdown/CSV exports.
type Handler struct {
	store        *store.Store
	offlineAfter time.Duration
	defaultLang  string
}

// NewHandler creates a new report HTTP handler.
func NewHandler(st *store.Store, offlineAfter time.Duration, defaultLang string) *Handler {
	if offlineAfter <= 0 {
		offlineAfter = 90 * time.Second
	}
	if defaultLang == "" {
		defaultLang = "zh-CN"
	}
	return &Handler{
		store:        st,
		offlineAfter: offlineAfter,
		defaultLang:  defaultLang,
	}
}

func (h *Handler) parseRequest(r *http.Request) (Request, string) {
	q := r.URL.Query()
	preset := strings.TrimSpace(q.Get("preset"))
	fromTS, _ := strconv.ParseInt(strings.TrimSpace(q.Get("from")), 10, 64)
	toTS, _ := strconv.ParseInt(strings.TrimSpace(q.Get("to")), 10, 64)
	scope := strings.TrimSpace(q.Get("scope"))
	lang := strings.TrimSpace(q.Get("lang"))
	if lang == "" {
		lang = h.defaultLang
	}
	csvMode := strings.ToLower(strings.TrimSpace(q.Get("csv_mode")))
	if csvMode != "daily" {
		csvMode = "summary"
	}
	var hostIDs []string
	if rawIDs := strings.TrimSpace(q.Get("host_ids")); rawIDs != "" {
		for _, part := range strings.Split(rawIDs, ",") {
			if p := strings.TrimSpace(part); p != "" {
				hostIDs = append(hostIDs, p)
			}
		}
	}
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = "html"
	}
	return Request{
		Preset:  preset,
		FromTS:  fromTS,
		ToTS:    toTS,
		Scope:   scope,
		HostIDs: hostIDs,
		Lang:    lang,
		CSVMode: csvMode,
	}, format
}

// HandlePreview handles GET /api/v1/reports/preview and returns structured JSON for the UI modal.
func (h *Handler) HandlePreview(w http.ResponseWriter, r *http.Request) {
	req, _ := h.parseRequest(r)
	data, err := Build(r.Context(), h.store, req, time.Now(), h.offlineAfter)
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, "failed to build report preview")
		return
	}
	// Omit bulky per-day per-node CSV rows from JSON preview to keep UI payload lightweight
	data.DailyNodeRows = nil
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(data)
}

// HandleExport handles GET /api/v1/reports/export?format=html|md|csv[&inline=1].
func (h *Handler) HandleExport(w http.ResponseWriter, r *http.Request) {
	req, format := h.parseRequest(r)
	inline := r.URL.Query().Get("inline") == "1"

	data, err := Build(r.Context(), h.store, req, time.Now(), h.offlineAfter)
	if err != nil {
		writeJSONErr(w, http.StatusInternalServerError, "failed to build report export")
		return
	}

	fromDate := time.Unix(data.FromTS, 0).In(time.Local).Format("20060102")
	toDate := time.Unix(data.ToTS, 0).In(time.Local).Format("20060102")
	baseName := fmt.Sprintf("pulsegrid-report-%s-%s", fromDate, toDate)

	w.Header().Set("Cache-Control", "no-store")

	switch format {
	case "html":
		out, err := RenderHTML(data)
		if err != nil {
			writeJSONErr(w, http.StatusInternalServerError, "failed to render HTML report")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if inline {
			w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s.html"`, baseName))
		} else {
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.html"`, baseName))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)

	case "md", "markdown":
		out := RenderMarkdown(data)
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.md"`, baseName))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(out))

	case "csv":
		out, err := RenderCSV(data, req.CSVMode)
		if err != nil {
			writeJSONErr(w, http.StatusInternalServerError, "failed to render CSV report")
			return
		}
		suffix := "summary"
		if req.CSVMode == "daily" {
			suffix = "daily"
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.csv"`, baseName, suffix))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)

	default:
		writeJSONErr(w, http.StatusBadRequest, "unsupported format: use html, md, or csv")
	}
}

func writeJSONErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
