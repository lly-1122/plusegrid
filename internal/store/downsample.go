package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	bucket5mSec            int64 = 300
	bucket1hSec            int64 = 3600
	downsampleRawWindowSec int64 = 48 * 3600
	downsample5mWindowSec  int64 = 7 * 86400
)

// RetentionPolicy controls how long each tier is kept.
type RetentionPolicy struct {
	RawHours          int
	FiveMinDays       int
	OneHourDays       int
	ContainerDays     int
	MonitorResultDays int
	IncidentDays      int
}

// computeDownsampleFrom returns the incremental scan start timestamp for a tier.
// When an existing watermark is present, it aligns to bucket boundaries, overlaps
// by one full bucket to catch in-flight writes across bucket boundaries, and clamps
// to [minFrom, maxFrom]. minFrom rounds up (ceiling) to the first intact bucket
// boundary >= nowUnix-spanSec so partially-pruned retention-edge buckets are never
// overwritten with incomplete source rows.
func computeDownsampleFrom(nowUnix, spanSec, bucketSec, latestBucketTS int64, hasLatest bool) int64 {
	if bucketSec <= 0 {
		return 0
	}
	rawMin := nowUnix - spanSec
	var minFrom int64
	if rawMin > 0 {
		minFrom = ((rawMin + bucketSec - 1) / bucketSec) * bucketSec
	}
	if !hasLatest {
		return minFrom
	}
	alignedLatest := (latestBucketTS / bucketSec) * bucketSec
	from := alignedLatest - bucketSec
	if from < minFrom {
		return minFrom
	}
	maxFrom := (nowUnix/bucketSec)*bucketSec - bucketSec
	if maxFrom < minFrom {
		maxFrom = minFrom
	}
	if from > maxFrom {
		return maxFrom
	}
	return from
}

func (s *Store) listHostIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM hosts ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// latestBucketForHost returns the newest bucket_ts for a single host using an O(log N)
// primary-key index seek on (host_id, bucket_ts) rather than scanning the full table.
func (s *Store) latestBucketForHost(ctx context.Context, tier, hostID string) (int64, bool, error) {
	var query string
	switch tier {
	case "5m":
		query = `SELECT bucket_ts FROM host_metrics_5m WHERE host_id = ? ORDER BY bucket_ts DESC LIMIT 1`
	case "1h":
		query = `SELECT bucket_ts FROM host_metrics_1h WHERE host_id = ? ORDER BY bucket_ts DESC LIMIT 1`
	case "router1h":
		query = `SELECT bucket_ts FROM router_metrics_1h WHERE host_id = ? ORDER BY bucket_ts DESC LIMIT 1`
	default:
		return 0, false, fmt.Errorf("unknown downsample tier %q", tier)
	}

	var ts int64
	err := s.db.QueryRowContext(ctx, query, hostID).Scan(&ts)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return ts, true, nil
}

// RunDownsample incrementally aggregates raw -> 5m and 5m -> 1h buckets up to now
// using the default 48h raw / 7d 5m retention scan windows.
func (s *Store) RunDownsample(ctx context.Context, now time.Time) (buckets5m int, buckets1h int, err error) {
	return s.RunDownsampleWithPolicy(ctx, now, RetentionPolicy{
		RawHours:    int(downsampleRawWindowSec / 3600),
		FiveMinDays: int(downsample5mWindowSec / 86400),
	})
}

// RunDownsampleWithPolicy incrementally aggregates raw -> 5m and 5m -> 1h buckets
// up to now, clamping initial/stale watermarks to the configured retention windows.
func (s *Store) RunDownsampleWithPolicy(ctx context.Context, now time.Time, policy RetentionPolicy) (buckets5m int, buckets1h int, err error) {
	nowUnix := now.Unix()
	rawWindowSec := downsampleRawWindowSec
	if policy.RawHours > 0 {
		rawWindowSec = int64(policy.RawHours) * 3600
	}
	fiveMinWindowSec := downsample5mWindowSec
	if policy.FiveMinDays > 0 {
		fiveMinWindowSec = int64(policy.FiveMinDays) * 86400
	}

	b5, err := s.downsampleRawTo5m(ctx, nowUnix, rawWindowSec)
	if err != nil {
		return 0, 0, fmt.Errorf("downsample 5m: %w", err)
	}

	b1, err := s.downsample5mTo1h(ctx, nowUnix, fiveMinWindowSec)
	if err != nil {
		return b5, 0, fmt.Errorf("downsample 1h: %w", err)
	}

	if _, err := s.downsampleRouterRawTo1h(ctx, nowUnix, rawWindowSec); err != nil {
		return b5, b1, fmt.Errorf("downsample router 1h: %w", err)
	}
	return b5, b1, nil
}

type downsampleBucketKey struct {
	hostID   string
	bucketTS int64
}

type raw5mAcc struct {
	cpu       []float64
	mem       []float64
	diskSum   float64
	diskMax   float64
	diskRdSum float64
	diskWrSum float64
	netRxSum  float64
	netRxMax  float64
	netTxSum  float64
	netTxMax  float64
	load1Sum  float64
	load1Max  float64
}

func (s *Store) scanRawTo5mBuckets(ctx context.Context, hostID string, fromTS, toTS int64, buckets map[downsampleBucketKey]*raw5mAcc) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, cpu_pct, mem_pct, disk_pct,
		       disk_read_bps, disk_write_bps, net_rx_bps, net_tx_bps, load1
		FROM host_metrics_raw
		WHERE host_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var ts int64
		var cpu, mem, disk, dr, dw, rx, tx, l1 float64
		if err := rows.Scan(&ts, &cpu, &mem, &disk, &dr, &dw, &rx, &tx, &l1); err != nil {
			return err
		}
		k := downsampleBucketKey{hostID: hostID, bucketTS: (ts / bucket5mSec) * bucket5mSec}
		a, ok := buckets[k]
		if !ok {
			a = &raw5mAcc{}
			buckets[k] = a
		}
		a.cpu = append(a.cpu, cpu)
		a.mem = append(a.mem, mem)
		a.diskSum += disk
		if disk > a.diskMax {
			a.diskMax = disk
		}
		a.diskRdSum += dr
		a.diskWrSum += dw
		a.netRxSum += rx
		if rx > a.netRxMax {
			a.netRxMax = rx
		}
		a.netTxSum += tx
		if tx > a.netTxMax {
			a.netTxMax = tx
		}
		a.load1Sum += l1
		if l1 > a.load1Max {
			a.load1Max = l1
		}
	}
	return rows.Err()
}

func (s *Store) downsampleRawTo5m(ctx context.Context, toTS, windowSec int64) (int, error) {
	hostIDs, err := s.listHostIDs(ctx)
	if err != nil {
		return 0, err
	}
	if len(hostIDs) == 0 {
		return 0, nil
	}

	buckets := make(map[downsampleBucketKey]*raw5mAcc)
	for _, hostID := range hostIDs {
		latest, hasLatest, err := s.latestBucketForHost(ctx, "5m", hostID)
		if err != nil {
			return 0, err
		}
		fromTS := computeDownsampleFrom(toTS, windowSec, bucket5mSec, latest, hasLatest)
		if err := s.scanRawTo5mBuckets(ctx, hostID, fromTS, toTS, buckets); err != nil {
			return 0, err
		}
	}
	if len(buckets) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO host_metrics_5m (
			host_id, bucket_ts, samples,
			cpu_avg, cpu_max, cpu_p95,
			mem_avg, mem_max, mem_p95,
			disk_avg, disk_max,
			disk_read_avg, disk_write_avg,
			net_rx_avg, net_rx_max,
			net_tx_avg, net_tx_max,
			load1_avg, load1_max
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	for k, a := range buckets {
		n := len(a.cpu)
		if n == 0 {
			continue
		}
		fn := float64(n)
		cpuAvg, cpuMax := avgMax(a.cpu)
		memAvg, memMax := avgMax(a.mem)
		cpuP95 := percentile(a.cpu, 0.95)
		memP95 := percentile(a.mem, 0.95)

		if _, err := stmt.ExecContext(ctx,
			k.hostID, k.bucketTS, n,
			cpuAvg, cpuMax, cpuP95,
			memAvg, memMax, memP95,
			a.diskSum/fn, a.diskMax,
			a.diskRdSum/fn, a.diskWrSum/fn,
			a.netRxSum/fn, a.netRxMax,
			a.netTxSum/fn, a.netTxMax,
			a.load1Sum/fn, a.load1Max,
		); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(buckets), nil
}

type bucket1hAcc struct {
	samples     int
	buckets     int
	cpuWeighted float64
	cpuMax      float64
	cpuP95Vals  []float64
	memWeighted float64
	memMax      float64
	memP95Vals  []float64
	diskSum     float64
	diskMax     float64
	diskRdSum   float64
	diskWrSum   float64
	netRxSum    float64
	netRxMax    float64
	netTxSum    float64
	netTxMax    float64
	load1Sum    float64
	load1Max    float64
}

func (s *Store) scan5mTo1hBuckets(ctx context.Context, hostID string, fromTS, toTS int64, buckets map[downsampleBucketKey]*bucket1hAcc) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket_ts, samples,
		       cpu_avg, cpu_max, cpu_p95,
		       mem_avg, mem_max, mem_p95,
		       disk_avg, disk_max,
		       disk_read_avg, disk_write_avg,
		       net_rx_avg, net_rx_max,
		       net_tx_avg, net_tx_max,
		       load1_avg, load1_max
		FROM host_metrics_5m
		WHERE host_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
		ORDER BY bucket_ts ASC
	`, hostID, fromTS, toTS)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var bts int64
		var samples int
		var cAvg, cMax, cP95, mAvg, mMax, mP95, dAvg, dMax, dr, dw, rxAvg, rxMax, txAvg, txMax, lAvg, lMax float64
		if err := rows.Scan(
			&bts, &samples,
			&cAvg, &cMax, &cP95,
			&mAvg, &mMax, &mP95,
			&dAvg, &dMax,
			&dr, &dw,
			&rxAvg, &rxMax,
			&txAvg, &txMax,
			&lAvg, &lMax,
		); err != nil {
			return err
		}
		if samples <= 0 {
			samples = 1
		}
		k := downsampleBucketKey{hostID: hostID, bucketTS: (bts / bucket1hSec) * bucket1hSec}
		a, ok := buckets[k]
		if !ok {
			a = &bucket1hAcc{}
			buckets[k] = a
		}
		w := float64(samples)
		a.samples += samples
		a.buckets++
		a.cpuWeighted += cAvg * w
		if cMax > a.cpuMax {
			a.cpuMax = cMax
		}
		a.cpuP95Vals = append(a.cpuP95Vals, cP95)
		a.memWeighted += mAvg * w
		if mMax > a.memMax {
			a.memMax = mMax
		}
		a.memP95Vals = append(a.memP95Vals, mP95)
		a.diskSum += dAvg
		if dMax > a.diskMax {
			a.diskMax = dMax
		}
		a.diskRdSum += dr
		a.diskWrSum += dw
		a.netRxSum += rxAvg
		if rxMax > a.netRxMax {
			a.netRxMax = rxMax
		}
		a.netTxSum += txAvg
		if txMax > a.netTxMax {
			a.netTxMax = txMax
		}
		a.load1Sum += lAvg
		if lMax > a.load1Max {
			a.load1Max = lMax
		}
	}
	return rows.Err()
}

func (s *Store) downsample5mTo1h(ctx context.Context, toTS, windowSec int64) (int, error) {
	hostIDs, err := s.listHostIDs(ctx)
	if err != nil {
		return 0, err
	}
	if len(hostIDs) == 0 {
		return 0, nil
	}

	buckets := make(map[downsampleBucketKey]*bucket1hAcc)
	for _, hostID := range hostIDs {
		latest, hasLatest, err := s.latestBucketForHost(ctx, "1h", hostID)
		if err != nil {
			return 0, err
		}
		fromTS := computeDownsampleFrom(toTS, windowSec, bucket1hSec, latest, hasLatest)
		if err := s.scan5mTo1hBuckets(ctx, hostID, fromTS, toTS, buckets); err != nil {
			return 0, err
		}
	}
	if len(buckets) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO host_metrics_1h (
			host_id, bucket_ts, samples,
			cpu_avg, cpu_max, cpu_p95,
			mem_avg, mem_max, mem_p95,
			disk_avg, disk_max,
			disk_read_avg, disk_write_avg,
			net_rx_avg, net_rx_max,
			net_tx_avg, net_tx_max,
			load1_avg, load1_max
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	for k, a := range buckets {
		if a.samples <= 0 || a.buckets <= 0 {
			continue
		}
		ws := float64(a.samples)
		fb := float64(a.buckets)
		if _, err := stmt.ExecContext(ctx,
			k.hostID, k.bucketTS, a.samples,
			a.cpuWeighted/ws, a.cpuMax, percentile(a.cpuP95Vals, 0.95),
			a.memWeighted/ws, a.memMax, percentile(a.memP95Vals, 0.95),
			a.diskSum/fb, a.diskMax,
			a.diskRdSum/fb, a.diskWrSum/fb,
			a.netRxSum/fb, a.netRxMax,
			a.netTxSum/fb, a.netTxMax,
			a.load1Sum/fb, a.load1Max,
		); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(buckets), nil
}

type router1hAcc struct {
	samples            int
	c0Sum, c0Max       float64
	c1Sum, c1Max       float64
	ctVals             []float64
	ctSum              float64
	ctMax              int
	ctLimit            int
	memAvailMin        uint64
	guardsSamples      int
	guardsOKSamples    int
	wifiRadioSamples   int
	wifiRadioUpSamples int
	wifiClientsSum     float64
	wifiClientsMax     int
	wifiSigVals        []float64
	wifiSigMin         float64
	hasWifiSigMin      bool
	tempSum, tempMax   float64
}

func (s *Store) downsampleRouterRawTo1h(ctx context.Context, toTS, windowSec int64) (int, error) {
	hostIDs, err := s.listHostIDs(ctx)
	if err != nil || len(hostIDs) == 0 {
		return 0, err
	}

	buckets := make(map[downsampleBucketKey]*router1hAcc)
	for _, hostID := range hostIDs {
		latest, hasLatest, err := s.latestBucketForHost(ctx, "router1h", hostID)
		if err != nil {
			return 0, err
		}
		fromTS := computeDownsampleFrom(toTS, windowSec, bucket1hSec, latest, hasLatest)
		rows, err := s.db.QueryContext(ctx, `
			SELECT ts, cpu0_softirq_pct, cpu1_softirq_pct,
			       conntrack_entries, conntrack_limit,
			       wifi_clients_count, wifi_avg_signal_dbm, wifi_min_signal_dbm, temp_c,
			       mem_avail_bytes, guards_ok, wifi_radio_up
			FROM router_metrics_raw
			WHERE host_id = ? AND ts >= ? AND ts <= ?
			ORDER BY ts ASC
		`, hostID, fromTS, toTS)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var ts int64
			var c0s, c1s, wAvgSig, wMinSig, tempC float64
			var ct, ctLim, wClients, guardsOK, wRadioUp int
			var memAvail int64
			if err := rows.Scan(
				&ts, &c0s, &c1s,
				&ct, &ctLim,
				&wClients, &wAvgSig, &wMinSig, &tempC,
				&memAvail, &guardsOK, &wRadioUp,
			); err != nil {
				rows.Close()
				return 0, err
			}
			k := downsampleBucketKey{hostID: hostID, bucketTS: (ts / bucket1hSec) * bucket1hSec}
			a, ok := buckets[k]
			if !ok {
				a = &router1hAcc{}
				buckets[k] = a
			}
			a.samples++
			a.c0Sum += c0s
			if c0s > a.c0Max {
				a.c0Max = c0s
			}
			a.c1Sum += c1s
			if c1s > a.c1Max {
				a.c1Max = c1s
			}
			a.ctVals = append(a.ctVals, float64(ct))
			a.ctSum += float64(ct)
			if ct > a.ctMax {
				a.ctMax = ct
			}
			if ctLim > a.ctLimit {
				a.ctLimit = ctLim
			}
			if memAvail > 0 {
				u := uint64(memAvail)
				if a.memAvailMin == 0 || u < a.memAvailMin {
					a.memAvailMin = u
				}
			}
			if guardsOK >= 0 {
				a.guardsSamples++
				if guardsOK == 1 {
					a.guardsOKSamples++
				}
			}
			if wRadioUp >= 0 {
				a.wifiRadioSamples++
				if wRadioUp == 1 {
					a.wifiRadioUpSamples++
				}
			}
			a.wifiClientsSum += float64(wClients)
			if wClients > a.wifiClientsMax {
				a.wifiClientsMax = wClients
			}
			if wAvgSig < 0 {
				a.wifiSigVals = append(a.wifiSigVals, wAvgSig)
			}
			if wMinSig < 0 && (!a.hasWifiSigMin || wMinSig < a.wifiSigMin) {
				a.wifiSigMin = wMinSig
				a.hasWifiSigMin = true
			}
			a.tempSum += tempC
			if tempC > a.tempMax {
				a.tempMax = tempC
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return 0, err
		}
		rows.Close()
	}
	if len(buckets) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO router_metrics_1h (
			host_id, bucket_ts, samples,
			cpu0_softirq_avg, cpu0_softirq_max,
			cpu1_softirq_avg, cpu1_softirq_max,
			conntrack_avg, conntrack_p95, conntrack_max, conntrack_limit,
			mem_avail_min_bytes, guards_samples, guards_ok_samples,
			wifi_radio_samples, wifi_radio_up_samples,
			wifi_clients_avg, wifi_clients_max,
			wifi_signal_median_dbm, wifi_signal_min_dbm,
			temp_avg, temp_max
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	for k, a := range buckets {
		if a.samples <= 0 {
			continue
		}
		fn := float64(a.samples)
		ctP95 := percentile(a.ctVals, 0.95)
		sigMed := percentile(a.wifiSigVals, 0.50)
		if _, err := stmt.ExecContext(ctx,
			k.hostID, k.bucketTS, a.samples,
			a.c0Sum/fn, a.c0Max,
			a.c1Sum/fn, a.c1Max,
			a.ctSum/fn, ctP95, a.ctMax, a.ctLimit,
			int64(a.memAvailMin), a.guardsSamples, a.guardsOKSamples,
			a.wifiRadioSamples, a.wifiRadioUpSamples,
			a.wifiClientsSum/fn, a.wifiClientsMax,
			sigMed, a.wifiSigMin,
			a.tempSum/fn, a.tempMax,
		); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(buckets), nil
}

// RunRetentionCleanup prunes expired raw/5m/1h/container metrics and expired sessions.
func (s *Store) RunRetentionCleanup(ctx context.Context, now time.Time, policy RetentionPolicy) (deleted int64, err error) {
	if policy.RawHours <= 0 {
		policy.RawHours = 48
	}
	if policy.FiveMinDays <= 0 {
		policy.FiveMinDays = 30
	}
	if policy.OneHourDays <= 0 {
		policy.OneHourDays = 365
	}
	if policy.ContainerDays <= 0 {
		policy.ContainerDays = 7
	}

	probeDays := policy.MonitorResultDays
	if probeDays <= 0 {
		probeDays = 30
	}
	incidentDays := policy.IncidentDays
	if incidentDays <= 0 {
		incidentDays = 90
	}

	nowUnix := now.Unix()
	jobs := []struct {
		query  string
		cutoff int64
	}{
		{`DELETE FROM host_metrics_raw WHERE ts < ?`, nowUnix - int64(policy.RawHours)*3600},
		{`DELETE FROM router_metrics_raw WHERE ts < ?`, nowUnix - int64(policy.RawHours)*3600},
		{`DELETE FROM host_metrics_5m WHERE bucket_ts < ?`, nowUnix - int64(policy.FiveMinDays)*86400},
		{`DELETE FROM host_metrics_1h WHERE bucket_ts < ?`, nowUnix - int64(policy.OneHourDays)*86400},
		{`DELETE FROM router_metrics_1h WHERE bucket_ts < ?`, nowUnix - int64(policy.OneHourDays)*86400},
		{`DELETE FROM db_metrics_raw WHERE ts < ?`, nowUnix - int64(policy.OneHourDays)*86400},
		{`DELETE FROM container_metrics WHERE ts < ?`, nowUnix - int64(policy.ContainerDays)*86400},
		{`DELETE FROM monitor_results WHERE ts < ?`, nowUnix - int64(probeDays)*86400},
		{`DELETE FROM db_param_changes WHERE ts < ?`, nowUnix - int64(incidentDays)*86400},
		{`DELETE FROM prom_custom_metrics_raw WHERE ts < ?`, nowUnix - int64(policy.ContainerDays)*86400},
		{`DELETE FROM incidents WHERE status = 'resolved' AND resolved_at > 0 AND resolved_at < ?`, nowUnix - int64(incidentDays)*86400},
		{`DELETE FROM silences WHERE ends_at < ?`, nowUnix - 7*86400},
		{`DELETE FROM sessions WHERE expires_at < ?`, nowUnix},
	}

	var total int64
	for _, j := range jobs {
		res, err := s.db.ExecContext(ctx, j.query, j.cutoff)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

// StartMaintenanceWorker launches the periodic downsampling & retention cleanup loop.
func (s *Store) StartMaintenanceWorker(ctx context.Context, policy RetentionPolicy, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	go func() {
		downsampleTicker := time.NewTicker(5 * time.Minute)
		cleanupTicker := time.NewTicker(1 * time.Hour)
		defer downsampleTicker.Stop()
		defer cleanupTicker.Stop()

		// Run an initial pass shortly after startup to catch up any unprocessed buckets.
		initTimer := time.NewTimer(15 * time.Second)
		defer initTimer.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-initTimer.C:
				if b5, b1, err := s.RunDownsampleWithPolicy(ctx, time.Now(), policy); err != nil {
					logger.Warn("initial downsample failed", "err", err)
				} else if b5 > 0 || b1 > 0 {
					logger.Info("initial downsample complete", "buckets_5m", b5, "buckets_1h", b1)
				}
			case <-downsampleTicker.C:
				if b5, b1, err := s.RunDownsampleWithPolicy(ctx, time.Now(), policy); err != nil {
					logger.Warn("downsample failed", "err", err)
				} else if b5 > 0 || b1 > 0 {
					logger.Debug("downsample complete", "buckets_5m", b5, "buckets_1h", b1)
				}
			case <-cleanupTicker.C:
				if del, err := s.RunRetentionCleanup(ctx, time.Now(), policy); err != nil {
					logger.Warn("retention cleanup failed", "err", err)
				} else if del > 0 {
					logger.Info("retention cleanup complete", "rows_deleted", del)
				}
			}
		}
	}()
}

func avgMax(vals []float64) (avg float64, max float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	sum := 0.0
	max = vals[0]
	for _, v := range vals {
		sum += v
		if v > max {
			max = v
		}
	}
	return sum / float64(len(vals)), max
}
