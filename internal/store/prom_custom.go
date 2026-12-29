package store

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"
)

// InsertPromCustomMetrics persists one scrape's custom Prometheus metric values for a host.
func (s *Store) InsertPromCustomMetrics(ctx context.Context, hostID string, ts int64, values map[string]float64) error {
	if len(values) == 0 || strings.TrimSpace(hostID) == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO prom_custom_metrics_raw (host_id, ts, metric_key, value)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(host_id, metric_key, ts) DO UPDATE SET value = excluded.value
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for key, val := range values {
		if strings.TrimSpace(key) == "" || math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		if _, err := stmt.ExecContext(ctx, hostID, ts, key, val); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// QueryPromCustomSeries queries time-series points for all configured custom metrics of a host
// within [fromTS, toTS], applying lightweight bucket averaging when a series exceeds 320 points.
func (s *Store) QueryPromCustomSeries(ctx context.Context, hostID string, specs []PromCustomMetricSpec, fromTS, toTS int64) ([]PromCustomSeries, error) {
	norm := NormalizeCustomMetrics(specs)
	if len(norm) == 0 {
		return []PromCustomSeries{}, nil
	}
	if toTS <= 0 {
		toTS = time.Now().Unix()
	}
	if fromTS <= 0 || fromTS >= toTS {
		fromTS = toTS - 3600
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT metric_key, ts, value
		FROM prom_custom_metrics_raw
		WHERE host_id = ? AND ts >= ? AND ts <= ?
		ORDER BY metric_key ASC, ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byKey := make(map[string][]PromCustomPoint, len(norm))
	for rows.Next() {
		var key string
		var pt PromCustomPoint
		if err := rows.Scan(&key, &pt.TS, &pt.Value); err != nil {
			return nil, err
		}
		byKey[key] = append(byKey[key], pt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]PromCustomSeries, 0, len(norm))
	for _, spec := range norm {
		pts := byKey[spec.Key]
		if len(pts) > 320 {
			pts = downsampleCustomPoints(pts, 240)
		}
		if pts == nil {
			pts = []PromCustomPoint{}
		}
		out = append(out, PromCustomSeries{
			Key:         spec.Key,
			Metric:      spec.Metric,
			DisplayName: spec.DisplayName,
			Unit:        spec.Unit,
			Kind:        spec.Kind,
			Points:      pts,
		})
	}
	return out, nil
}

func downsampleCustomPoints(pts []PromCustomPoint, targetBuckets int) []PromCustomPoint {
	if len(pts) <= targetBuckets || targetBuckets <= 1 {
		return pts
	}
	minTS := pts[0].TS
	maxTS := pts[len(pts)-1].TS
	span := maxTS - minTS
	if span <= 0 {
		return pts
	}
	bucketSec := span / int64(targetBuckets)
	if bucketSec < 1 {
		bucketSec = 1
	}
	out := make([]PromCustomPoint, 0, targetBuckets+1)
	var curBucket int64 = -1
	var sum float64
	var count int
	flush := func() {
		if count > 0 {
			out = append(out, PromCustomPoint{
				TS:    curBucket,
				Value: math.Round((sum/float64(count))*1000) / 1000,
			})
		}
	}
	for _, p := range pts {
		b := (p.TS / bucketSec) * bucketSec
		if b != curBucket {
			flush()
			curBucket = b
			sum = p.Value
			count = 1
		} else {
			sum += p.Value
			count++
		}
	}
	flush()
	return out
}

// UpdateHostPromKind atomically locks an "auto" Prometheus host's prom_kind once detected
// so it routes cleanly to Hosts or Network without overwriting explicit user selections.
func (s *Store) UpdateHostPromKind(ctx context.Context, hostID, detectedKind string) error {
	kind := strings.ToLower(strings.TrimSpace(detectedKind))
	if kind != "node" && kind != "router" && kind != "app" {
		return nil
	}
	h, err := s.GetHostByID(ctx, hostID)
	if err != nil {
		return err
	}
	if !h.Config.IsPrometheusPull() {
		return nil
	}
	cur := strings.ToLower(strings.TrimSpace(h.Config.PromKind))
	if cur != "auto" {
		return nil
	}
	cfg := h.Config
	cfg.PromKind = kind
	cfgJSON, err := json.Marshal(cfg.ForStorage())
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	_, err = s.db.ExecContext(ctx, `UPDATE hosts SET config_json = ?, updated_at = ? WHERE id = ?`, string(cfgJSON), now, hostID)
	return err
}
