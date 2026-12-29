package report

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

const (
	maxCustomRangeDays = 366
	bucket5mSec        = int64(300)
	bucket1hSec        = int64(3600)
)

// ResolveTimeRange converts a preset or custom [fromTS, toTS] into validated Unix bounds.
func ResolveTimeRange(preset string, fromTS, toTS int64, now time.Time, loc *time.Location) (int64, int64, string) {
	if loc == nil {
		loc = time.Local
	}
	nowLoc := now.In(loc)
	nowUnix := now.Unix()

	p := strings.ToLower(strings.TrimSpace(preset))
	if p == "" {
		if fromTS > 0 && toTS > fromTS {
			p = "custom"
		} else {
			p = "30d"
		}
	}

	switch p {
	case "7d":
		return nowUnix - 7*86400, nowUnix, "7d"
	case "last_month":
		firstOfThisMonth := time.Date(nowLoc.Year(), nowLoc.Month(), 1, 0, 0, 0, 0, loc)
		firstOfLastMonth := firstOfThisMonth.AddDate(0, -1, 0)
		return firstOfLastMonth.Unix(), firstOfThisMonth.Unix() - 1, "last_month"
	case "custom":
		if toTS <= 0 {
			toTS = nowUnix
		}
		if toTS > nowUnix {
			toTS = nowUnix
		}
		if fromTS <= 0 || fromTS >= toTS {
			fromTS = toTS - 30*86400
		}
		if toTS-fromTS > maxCustomRangeDays*86400 {
			fromTS = toTS - maxCustomRangeDays*86400
		}
		return fromTS, toTS, "custom"
	default:
		return nowUnix - 30*86400, nowUnix, "30d"
	}
}

// Build collects, integrates, and validates all report dimensions from SQLite.
func Build(ctx context.Context, st *store.Store, req Request, now time.Time, offlineAfter time.Duration) (*ReportData, error) {
	if now.IsZero() {
		now = time.Now()
	}
	if offlineAfter <= 0 {
		offlineAfter = 90 * time.Second
	}
	loc := time.Local
	tzName, _ := now.In(loc).Zone()
	if tzName == "" {
		tzName = loc.String()
	}

	fromTS, toTS, normPreset := ResolveTimeRange(req.Preset, req.FromTS, req.ToTS, now, loc)
	windowSec := toTS - fromTS
	if windowSec <= 0 {
		windowSec = 1
	}

	lang := "zh-CN"
	if !IsZh(req.Lang) {
		lang = "en-US"
	}

	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = "all"
	}

	overviews, err := st.ListHostOverviews(ctx, now, offlineAfter)
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	routerSnaps, err := st.ListAllRouterSnapshots(ctx)
	if err != nil {
		return nil, fmt.Errorf("list router snapshots: %w", err)
	}

	selectedSet := make(map[string]bool, len(req.HostIDs))
	for _, id := range req.HostIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			selectedSet[trimmed] = true
		}
	}

	var filtered []store.HostOverview
	for _, h := range overviews {
		isNet := h.Config.EffectivePromKind(h.Router) == "router"
		switch scope {
		case "hosts":
			if isNet {
				continue
			}
		case "network":
			if !isNet {
				continue
			}
		case "custom":
			if len(selectedSet) > 0 && !selectedSet[h.ID] {
				continue
			}
		}
		filtered = append(filtered, h)
	}

	// Deterministic ordering: servers first (by name), then network devices (gateway -> ap -> generic -> name)
	sort.Slice(filtered, func(i, j int) bool {
		ni := filtered[i].Config.EffectivePromKind(filtered[i].Router) == "router"
		nj := filtered[j].Config.EffectivePromKind(filtered[j].Router) == "router"
		if ni != nj {
			return !ni
		}
		if ni {
			ri := roleRank(resolveNodeRole(filtered[i], routerSnaps[filtered[i].ID]))
			rj := roleRank(resolveNodeRole(filtered[j], routerSnaps[filtered[j].ID]))
			if ri != rj {
				return ri < rj
			}
		}
		return strings.ToLower(filtered[i].Name) < strings.ToLower(filtered[j].Name)
	})

	data := &ReportData{
		Version:     version.Version,
		GeneratedAt: now.Unix(),
		Preset:      normPreset,
		FromTS:      fromTS,
		ToTS:        toTS,
		WindowSec:   windowSec,
		Scope:       scope,
		Lang:        lang,
		Timezone:    tzName,
		Nodes:       make([]NodeReport, 0, len(filtered)),
		RouterAudits: make([]RouterAudit, 0),
		Probes:      make([]ProbeAudit, 0),
	}

	// Daily aggregators keyed by YYYY-MM-DD
	type dailyAcc struct {
		rx, tx      uint64
		hostBytes   uint64
		netBytes    uint64
		activeNodes map[string]bool
	}
	dailyMap := make(map[string]*dailyAcc)
	// Pre-populate all calendar days in [fromTS, toTS] when span <= 62 days so charts show clean continuous timelines
	if windowSec <= 62*86400 {
		startDay := time.Unix(fromTS, 0).In(loc)
		endDay := time.Unix(toTS, 0).In(loc)
		cur := time.Date(startDay.Year(), startDay.Month(), startDay.Day(), 0, 0, 0, 0, loc)
		end := time.Date(endDay.Year(), endDay.Month(), endDay.Day(), 0, 0, 0, 0, loc)
		for !cur.After(end) {
			dKey := cur.Format("2006-01-02")
			dailyMap[dKey] = &dailyAcc{activeNodes: make(map[string]bool)}
			cur = cur.AddDate(0, 0, 1)
		}
	}

	selectedHostIDs := make(map[string]bool, len(filtered))
	// Determine traffic aggregation basis before accumulating totals & daily trends:
	// If any gateway node is in scope, use gateway egress as the authoritative total
	// so downstream APs and LAN hosts are never double/triple-counted.
	hasGatewayInScope := false
	for _, h := range filtered {
		if resolveNodeRole(h, routerSnaps[h.ID]) == "gateway" {
			hasGatewayInScope = true
			break
		}
	}
	if hasGatewayInScope {
		data.Summary.TrafficBasis = "gateway"
	} else {
		data.Summary.TrafficBasis = "selected_sum"
	}

	var slaSum, covSum float64
	var slaCount int

	for _, h := range filtered {
		selectedHostIDs[h.ID] = true
		snap, hasSnap := routerSnaps[h.ID]
		isNet := h.Config.EffectivePromKind(h.Router) == "router"
		role := resolveNodeRole(h, snap)
		inTrafficBasis := !hasGatewayInScope || role == "gateway"

		nodeRep, nodeDaily, err := buildNodeReport(ctx, st, h, snap, hasSnap, isNet, role, fromTS, toTS, windowSec, loc)
		if err != nil {
			return nil, fmt.Errorf("build node %s: %w", h.ID, err)
		}

		// Router specialized audit (and feed exact MinMemAvailBytes back into NodeReport!)
		if isNet {
			rAudit, err := buildRouterAudit(ctx, st, h, snap, hasSnap, role, nodeRep, fromTS, toTS)
			if err != nil {
				return nil, fmt.Errorf("build router audit %s: %w", h.ID, err)
			}
			if rAudit.MinMemAvailBytes > 0 {
				nodeRep.MinMemAvailBytes = rAudit.MinMemAvailBytes
			}
			data.RouterAudits = append(data.RouterAudits, rAudit)
		}

		data.Nodes = append(data.Nodes, nodeRep)
		data.Summary.TotalNodes++
		if isNet {
			data.Summary.NetworkNodes++
			data.Summary.NetworkTrafficBytes += nodeRep.TotalBytes
		} else {
			data.Summary.HostNodes++
			data.Summary.HostTrafficBytes += nodeRep.TotalBytes
		}
		if h.Status == "online" {
			data.Summary.OnlineNodesNow++
		}
		if inTrafficBasis {
			data.Summary.TrafficBasisNodes++
			data.Summary.TotalRxBytes += nodeRep.RxBytes
			data.Summary.TotalTxBytes += nodeRep.TxBytes
			data.Summary.TotalTrafficBytes += nodeRep.TotalBytes
		}
		covSum += nodeRep.DataCoveragePct
		if nodeRep.DataCoveragePct < 95.0 {
			data.Summary.HasPartialCoverage = true
		}
		if nodeRep.Samples > 0 || h.LastSeenAt > 0 {
			slaSum += nodeRep.OnlineSLAPct
			slaCount++
		}

		for dKey, nd := range nodeDaily {
			acc, ok := dailyMap[dKey]
			if !ok {
				acc = &dailyAcc{activeNodes: make(map[string]bool)}
				dailyMap[dKey] = acc
			}
			if inTrafficBasis {
				acc.rx += nd.RxBytes
				acc.tx += nd.TxBytes
			}
			if isNet {
				acc.netBytes += nd.TotalBytes
			} else {
				acc.hostBytes += nd.TotalBytes
			}
			if nd.CoveredSec > 0 {
				acc.activeNodes[h.ID] = true
			}
			data.DailyNodeRows = append(data.DailyNodeRows, nd)
		}
	}

	if data.Summary.TotalNodes > 0 {
		data.Summary.AvgDataCoveragePct = round1(covSum / float64(data.Summary.TotalNodes))
	}
	if slaCount > 0 {
		data.Summary.OverallSLAPct = round2(slaSum / float64(slaCount))
	}

	// Sort DailyTraffic chronologically
	dayKeys := make([]string, 0, len(dailyMap))
	for k := range dailyMap {
		dayKeys = append(dayKeys, k)
	}
	sort.Strings(dayKeys)
	data.DailyTraffic = make([]DailyTrafficPoint, 0, len(dayKeys))
	for _, k := range dayKeys {
		a := dailyMap[k]
		data.DailyTraffic = append(data.DailyTraffic, DailyTrafficPoint{
			Date:            k,
			RxBytes:         a.rx,
			TxBytes:         a.tx,
			TotalBytes:      a.rx + a.tx,
			HostBytes:       a.hostBytes,
			NetworkBytes:    a.netBytes,
			ActiveNodeCount: len(a.activeNodes),
		})
	}
	sort.Slice(data.DailyNodeRows, func(i, j int) bool {
		if data.DailyNodeRows[i].Date != data.DailyNodeRows[j].Date {
			return data.DailyNodeRows[i].Date < data.DailyNodeRows[j].Date
		}
		return data.DailyNodeRows[i].NodeName < data.DailyNodeRows[j].NodeName
	})

	// Synthetic Uptime & SSL Probes (included for "all" and "hosts" scopes)
	includeProbes := scope == "all" || scope == "hosts"
	if includeProbes {
		probes, err := buildProbeAudits(ctx, st, fromTS, toTS)
		if err != nil {
			return nil, fmt.Errorf("build probe audits: %w", err)
		}
		data.Probes = probes
	}

	// Incidents Review
	incAudit, err := buildIncidentAudit(ctx, st, fromTS, toTS, scope, selectedHostIDs, includeProbes)
	if err != nil {
		return nil, fmt.Errorf("build incident audit: %w", err)
	}
	data.IncidentAudit = incAudit
	data.Summary.IncidentsTotal = incAudit.Total
	data.Summary.IncidentsCritical = incAudit.Critical
	data.Summary.IncidentsWarning = incAudit.Warning
	data.Summary.AvgMTTRSec = incAudit.AvgMTTRSec

	return data, nil
}

// observationSlice represents one non-overlapping observed interval for accurate integration.
type observationSlice struct {
	ts           int64
	coveredSec   float64
	samples      int
	rxAvg, rxMax float64
	txAvg, txMax float64
	cpuAvg       float64
	cpuP95       float64
	cpuMax       float64
	memAvg       float64
	memP95       float64
	memMax       float64
	diskAvg      float64
	diskMax      float64
	load1Avg     float64
	load1Max     float64
}

func buildNodeReport(
	ctx context.Context,
	st *store.Store,
	h store.HostOverview,
	snap store.RouterSnapshot,
	hasSnap bool,
	isNet bool,
	role string,
	fromTS, toTS, windowSec int64,
	loc *time.Location,
) (NodeReport, map[string]DailyNodeTraffic, error) {
	rep := NodeReport{
		HostID:         h.ID,
		Name:           h.Name,
		Hostname:       h.Hostname,
		Platform:       h.Platform,
		Arch:           h.Arch,
		IsNetwork:      isNet,
		Role:           role,
		StatusNow:      h.Status,
		CPUCores:       h.CPUCores,
		MemTotalBytes:  h.MemTotalBytes,
		DiskTotalBytes: h.DiskTotalBytes,
	}
	if len(h.IPAddrs) > 0 {
		rep.PrimaryIP = h.IPAddrs[0]
	}
	if hasSnap && snap.Payload.WanInterface != "" {
		rep.WanInterface = snap.Payload.WanInterface
	} else if h.Config.WanInterface != "" {
		rep.WanInterface = h.Config.WanInterface
	}

	intervalSec := float64(h.Config.IntervalSec)
	if intervalSec < 5 {
		if isNet {
			intervalSec = 30
		} else {
			intervalSec = 15
		}
	}
	if intervalSec > 120 {
		intervalSec = 120
	}

	slices, err := loadStitchedObservations(ctx, st, h.ID, fromTS, toTS, intervalSec)
	if err != nil {
		return rep, nil, err
	}

	daily := make(map[string]DailyNodeTraffic)
	if len(slices) == 0 {
		return rep, daily, nil
	}

	var (
		totalCoveredSec float64
		totalRxFloat    float64
		totalTxFloat    float64
		sampleWeightSum float64
		cpuWeightedSum  float64
		memWeightedSum  float64
		diskWeightedSum float64
		loadWeightedSum float64

		rxRates    = make([]float64, 0, len(slices))
		txRates    = make([]float64, 0, len(slices))
		totalRates = make([]float64, 0, len(slices))
		cpuP95s    = make([]float64, 0, len(slices))
		memP95s    = make([]float64, 0, len(slices))
	)

	rep.FirstSampleTS = slices[0].ts
	rep.LastSampleTS = slices[len(slices)-1].ts
	rep.DiskStartPct = round1(slices[0].diskAvg)
	rep.DiskEndPct = round1(slices[len(slices)-1].diskAvg)
	rep.DiskDeltaPct = round1(rep.DiskEndPct - rep.DiskStartPct)

	for _, sl := range slices {
		if sl.coveredSec <= 0 {
			continue
		}
		w := float64(sl.samples)
		if w <= 0 {
			w = 1
		}
		rep.Samples += sl.samples
		totalCoveredSec += sl.coveredSec

		rxB := math.Max(0, sl.rxAvg) * sl.coveredSec
		txB := math.Max(0, sl.txAvg) * sl.coveredSec
		totalRxFloat += rxB
		totalTxFloat += txB

		rxRates = append(rxRates, sl.rxAvg)
		txRates = append(txRates, sl.txAvg)
		totalRates = append(totalRates, sl.rxAvg+sl.txAvg)

		if sl.rxMax > rep.PeakRxBPS {
			rep.PeakRxBPS = sl.rxMax
		}
		if sl.txMax > rep.PeakTxBPS {
			rep.PeakTxBPS = sl.txMax
		}
		// Use max(avgSum, maxRx, maxTx) as conservative non-inflating peak total bandwidth
		candPeak := sl.rxAvg + sl.txAvg
		if sl.rxMax > candPeak {
			candPeak = sl.rxMax
		}
		if sl.txMax > candPeak {
			candPeak = sl.txMax
		}
		if candPeak > rep.PeakTotalBPS {
			rep.PeakTotalBPS = candPeak
			rep.PeakTotalTS = sl.ts
		}

		sampleWeightSum += w
		cpuWeightedSum += sl.cpuAvg * w
		memWeightedSum += sl.memAvg * w
		diskWeightedSum += sl.diskAvg * w
		loadWeightedSum += sl.load1Avg * w

		if sl.cpuMax > rep.CPUMax {
			rep.CPUMax = sl.cpuMax
		}
		if sl.memMax > rep.MemMax {
			rep.MemMax = sl.memMax
		}
		if sl.diskMax > rep.DiskMax {
			rep.DiskMax = sl.diskMax
		}
		if sl.load1Max > rep.Load1Max {
			rep.Load1Max = sl.load1Max
		}
		cpuP95s = append(cpuP95s, sl.cpuP95)
		memP95s = append(memP95s, sl.memP95)

		dKey := time.Unix(sl.ts, 0).In(loc).Format("2006-01-02")
		curD := daily[dKey]
		curD.Date = dKey
		curD.HostID = h.ID
		curD.NodeName = h.Name
		curD.Role = role
		curD.RxBytes += uint64(math.Round(rxB))
		curD.TxBytes += uint64(math.Round(txB))
		curD.TotalBytes = curD.RxBytes + curD.TxBytes
		curD.CoveredSec += int64(math.Round(sl.coveredSec))
		daily[dKey] = curD
	}

	rep.CoveredSec = int64(math.Round(totalCoveredSec))
	if rep.CoveredSec > windowSec {
		rep.CoveredSec = windowSec
	}
	rep.DataCoveragePct = round1(clampPct(float64(rep.CoveredSec) / float64(windowSec) * 100))

	// Online SLA is computed over the host's active lifecycle inside [fromTS, toTS]
	// so newly onboarded devices aren't falsely marked as having 99% downtime before they existed.
	activeStart := fromTS
	if h.CreatedAt > activeStart && h.CreatedAt < toTS {
		activeStart = h.CreatedAt
	}
	if rep.FirstSampleTS > 0 && rep.FirstSampleTS < activeStart {
		activeStart = rep.FirstSampleTS
	}
	activeSpan := toTS - activeStart
	if activeSpan <= 0 {
		activeSpan = 1
	}
	rep.OnlineSLAPct = round2(clampPct(float64(rep.CoveredSec) / float64(activeSpan) * 100))

	rep.RxBytes = uint64(math.Round(totalRxFloat))
	rep.TxBytes = uint64(math.Round(totalTxFloat))
	rep.TotalBytes = rep.RxBytes + rep.TxBytes
	if rep.TotalBytes > 0 {
		rep.RxSharePct = round1(float64(rep.RxBytes) / float64(rep.TotalBytes) * 100)
		rep.TxSharePct = round1(100 - rep.RxSharePct)
	}
	if totalCoveredSec > 0 {
		rep.AvgRxBPS = math.Round(totalRxFloat / totalCoveredSec)
		rep.AvgTxBPS = math.Round(totalTxFloat / totalCoveredSec)
		rep.AvgTotalBPS = math.Round((totalRxFloat + totalTxFloat) / totalCoveredSec)
	}
	rep.P95RxBPS = math.Round(percentileFloat(rxRates, 0.95))
	rep.P95TxBPS = math.Round(percentileFloat(txRates, 0.95))
	rep.P95TotalBPS = math.Round(percentileFloat(totalRates, 0.95))
	rep.PeakRxBPS = math.Round(rep.PeakRxBPS)
	rep.PeakTxBPS = math.Round(rep.PeakTxBPS)
	rep.PeakTotalBPS = math.Round(rep.PeakTotalBPS)

	if sampleWeightSum > 0 {
		rep.CPUAvg = round1(cpuWeightedSum / sampleWeightSum)
		rep.MemAvg = round1(memWeightedSum / sampleWeightSum)
		rep.DiskAvg = round1(diskWeightedSum / sampleWeightSum)
		rep.Load1Avg = round2(loadWeightedSum / sampleWeightSum)
	}
	rep.CPUP95 = round1(percentileFloat(cpuP95s, 0.95))
	rep.CPUMax = round1(rep.CPUMax)
	rep.MemP95 = round1(percentileFloat(memP95s, 0.95))
	rep.MemMax = round1(rep.MemMax)
	rep.DiskMax = round1(rep.DiskMax)
	rep.Load1Max = round2(rep.Load1Max)

	// Conservative fallback for router MinMemAvailBytes if router_metrics_raw predates mem_avail_bytes column
	if isNet && rep.MemTotalBytes > 0 && rep.MemMax > 0 {
		availFrac := math.Max(0, 1.0-rep.MemMax/100.0)
		rep.MinMemAvailBytes = uint64(math.Round(float64(rep.MemTotalBytes) * availFrac))
	}

	return rep, daily, nil
}

// loadStitchedObservations combines 1h (oldest) + 5m (middle up to 30d) + raw (newest tail / short window)
// without overlapping or extrapolating across offline gaps.
func loadStitchedObservations(
	ctx context.Context,
	st *store.Store,
	hostID string,
	fromTS, toTS int64,
	intervalSec float64,
) ([]observationSlice, error) {
	spanSec := toTS - fromTS
	var out []observationSlice

	// Short windows (<= 6h): prefer exact raw points directly if present
	if spanSec <= 6*3600 {
		raw, err := st.QueryHostRawInRange(ctx, hostID, fromTS, toTS)
		if err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			return rawPointsToSlices(raw, intervalSec), nil
		}
	}

	// Load 5m buckets covering [fromTS, toTS] (retained up to 30d)
	b5, err := st.QueryHostDownsampledInRange(ctx, "host_metrics_5m", hostID, fromTS, toTS)
	if err != nil {
		return nil, err
	}

	// If window extends earlier than the first 5m bucket (e.g. >30d custom range or pruned 5m), fill prefix from 1h buckets
	headEnd := toTS
	if len(b5) > 0 {
		headEnd = b5[0].BucketTS - 1
	}
	if headEnd >= fromTS {
		b1, err := st.QueryHostDownsampledInRange(ctx, "host_metrics_1h", hostID, fromTS, headEnd)
		if err != nil {
			return nil, err
		}
		for _, p := range b1 {
			out = append(out, bucketToSlice(p, bucket1hSec, fromTS, toTS, intervalSec))
		}
	}

	for _, p := range b5 {
		out = append(out, bucketToSlice(p, bucket5mSec, fromTS, toTS, intervalSec))
	}

	// Fill live tail newer than the newest 5m bucket from raw points
	tailStart := fromTS
	if len(b5) > 0 {
		tailStart = b5[len(b5)-1].BucketTS + bucket5mSec
	} else if len(out) > 0 {
		tailStart = out[len(out)-1].ts + bucket1hSec
	}
	if tailStart <= toTS {
		rawTail, err := st.QueryHostRawInRange(ctx, hostID, tailStart, toTS)
		if err != nil {
			return nil, err
		}
		if len(rawTail) > 0 {
			out = append(out, rawPointsToSlices(rawTail, intervalSec)...)
		}
	}

	return out, nil
}

func bucketToSlice(p store.DownsampledMetricPoint, bucketSec, fromTS, toTS int64, intervalSec float64) observationSlice {
	bStart := p.BucketTS
	bEnd := p.BucketTS + bucketSec
	if bStart < fromTS {
		bStart = fromTS
	}
	if bEnd > toTS {
		bEnd = toTS
	}
	clippedDur := float64(bEnd - bStart)
	if clippedDur < 0 {
		clippedDur = 0
	}
	// Never extrapolate over offline gaps inside a partial bucket:
	// cap covered seconds by samples * intervalSec (+ 1 interval grace for clock jitter).
	maxObserved := float64(p.Samples)*intervalSec + intervalSec*0.5
	covered := clippedDur
	if p.Samples > 0 && maxObserved < covered {
		covered = maxObserved
	}
	return observationSlice{
		ts:         bStart,
		coveredSec: covered,
		samples:    p.Samples,
		rxAvg:      p.NetRxAvg,
		rxMax:      p.NetRxMax,
		txAvg:      p.NetTxAvg,
		txMax:      p.NetTxMax,
		cpuAvg:     p.CPUAvg,
		cpuP95:     p.CPUP95,
		cpuMax:     p.CPUMax,
		memAvg:     p.MemAvg,
		memP95:     p.MemP95,
		memMax:     p.MemMax,
		diskAvg:    p.DiskAvg,
		diskMax:    p.DiskMax,
		load1Avg:   p.Load1Avg,
		load1Max:   p.Load1Max,
	}
}

func rawPointsToSlices(raw []store.HostMetricPoint, intervalSec float64) []observationSlice {
	if len(raw) == 0 {
		return nil
	}
	maxGap := intervalSec * 3.0
	if maxGap < 180 {
		maxGap = 180
	}
	out := make([]observationSlice, 0, len(raw))
	for i, p := range raw {
		dt := intervalSec
		if i > 0 {
			diff := float64(p.TS - raw[i-1].TS)
			if diff <= 0 {
				continue
			}
			if diff <= maxGap {
				dt = diff
			} else {
				// Offline gap: do NOT integrate traffic across the silent period
				dt = intervalSec
			}
		}
		out = append(out, observationSlice{
			ts:         p.TS,
			coveredSec: dt,
			samples:    1,
			rxAvg:      p.NetRxBPS,
			rxMax:      p.NetRxBPS,
			txAvg:      p.NetTxBPS,
			txMax:      p.NetTxBPS,
			cpuAvg:     p.CPUPct,
			cpuP95:     p.CPUPct,
			cpuMax:     p.CPUPct,
			memAvg:     p.MemPct,
			memP95:     p.MemPct,
			memMax:     p.MemPct,
			diskAvg:    p.DiskPct,
			diskMax:    p.DiskPct,
			load1Avg:   p.Load1,
			load1Max:   p.Load1,
		})
	}
	return out
}

func buildRouterAudit(
	ctx context.Context,
	st *store.Store,
	h store.HostOverview,
	snap store.RouterSnapshot,
	hasSnap bool,
	role string,
	nodeRep NodeReport,
	fromTS, toTS int64,
) (RouterAudit, error) {
	audit := RouterAudit{
		HostID:           h.ID,
		Name:             h.Name,
		Role:             role,
		MinMemAvailBytes: nodeRep.MinMemAvailBytes,
	}
	if hasSnap {
		audit.HasCampusGuards = snap.HasCampusGuards
		if snap.ConntrackLimit > 0 {
			audit.ConntrackLimit = snap.ConntrackLimit
		}
		if snap.Role == "ap" || snap.WifiRadioUp >= 0 || len(snap.Payload.WifiRadios) > 0 {
			audit.HasWifiRadio = true
			if len(snap.Payload.WifiRadios) > 0 {
				audit.WifiSSID = snap.Payload.WifiRadios[0].SSID
			}
		}
		if len(snap.Payload.Devices) > 0 {
			audit.TopDevicesSnapshotTS = snap.TS
			var totalAll uint64
			for _, dev := range snap.Payload.Devices {
				totalAll += dev.RxBytesTotal + dev.TxBytesTotal
			}
			limit := len(snap.Payload.Devices)
			if limit > 10 {
				limit = 10
			}
			audit.TopDevices = make([]RouterTopDevice, 0, limit)
			for _, dev := range snap.Payload.Devices[:limit] {
				tot := dev.RxBytesTotal + dev.TxBytesTotal
				share := 0.0
				if totalAll > 0 {
					share = round1(float64(tot) / float64(totalAll) * 100)
				}
				name := strings.TrimSpace(dev.Name)
				if name == "" {
					name = dev.IP
				}
				if name == "" {
					name = dev.MAC
				}
				audit.TopDevices = append(audit.TopDevices, RouterTopDevice{
					Name:       name,
					IP:         dev.IP,
					MAC:        dev.MAC,
					RxBytes:    dev.RxBytesTotal,
					TxBytes:    dev.TxBytesTotal,
					TotalBytes: tot,
					SharePct:   share,
				})
			}
		}
	}

	hourly, err := st.QueryRouterHourly(ctx, h.ID, fromTS, toTS)
	if err != nil {
		return audit, err
	}
	rawStart := fromTS
	if len(hourly) > 0 {
		rawStart = hourly[len(hourly)-1].BucketTS + bucket1hSec
	}
	var rawTail []store.RouterMetricPoint
	if rawStart <= toTS {
		rawTail, err = st.QueryRouterRaw(ctx, h.ID, rawStart, toTS)
		if err != nil {
			return audit, err
		}
	}

	var (
		wSum             float64
		c0Sum, c1Sum     float64
		ctSum            float64
		ctP95Vals        []float64
		wifiCliSum       float64
		wifiSigMedVals   []float64
		hasWifiSigMin    bool
		tempSum          float64
		tempWeight       float64
		guardsSamples    int
		guardsOKSamples  int
		radioSamples     int
		radioUpSamples   int
		exactMinMemAvail uint64
	)

	for _, b := range hourly {
		w := float64(b.Samples)
		if w <= 0 {
			w = 1
		}
		audit.Samples += b.Samples
		wSum += w
		c0Sum += b.CPU0SoftIRQAvg * w
		c1Sum += b.CPU1SoftIRQAvg * w
		if b.CPU0SoftIRQMax > audit.CPU0SoftIRQMax {
			audit.CPU0SoftIRQMax = b.CPU0SoftIRQMax
		}
		if b.CPU1SoftIRQMax > audit.CPU1SoftIRQMax {
			audit.CPU1SoftIRQMax = b.CPU1SoftIRQMax
		}
		ctSum += b.ConntrackAvg * w
		if b.ConntrackP95 > 0 {
			ctP95Vals = append(ctP95Vals, b.ConntrackP95)
		}
		if b.ConntrackMax > audit.ConntrackMax {
			audit.ConntrackMax = b.ConntrackMax
		}
		if b.ConntrackLimit > audit.ConntrackLimit {
			audit.ConntrackLimit = b.ConntrackLimit
		}
		if b.MemAvailMinBytes > 0 && (exactMinMemAvail == 0 || b.MemAvailMinBytes < exactMinMemAvail) {
			exactMinMemAvail = b.MemAvailMinBytes
		}
		guardsSamples += b.GuardsSamples
		guardsOKSamples += b.GuardsOKSamples
		radioSamples += b.WifiRadioSamples
		radioUpSamples += b.WifiRadioUpSamples
		wifiCliSum += b.WifiClientsAvg * w
		if b.WifiClientsMax > audit.WifiClientsMax {
			audit.WifiClientsMax = b.WifiClientsMax
		}
		if b.WifiSignalMedianDBM < 0 {
			wifiSigMedVals = append(wifiSigMedVals, b.WifiSignalMedianDBM)
		}
		if b.WifiSignalMinDBM < 0 && (!hasWifiSigMin || b.WifiSignalMinDBM < audit.WifiSignalMinDBM) {
			audit.WifiSignalMinDBM = b.WifiSignalMinDBM
			hasWifiSigMin = true
		}
		if b.TempAvg > 0 {
			tempSum += b.TempAvg * w
			tempWeight += w
		}
		if b.TempMax > audit.TempMaxC {
			audit.TempMaxC = b.TempMax
		}
	}

	for _, r := range rawTail {
		audit.Samples++
		wSum += 1
		c0Sum += r.CPU0SoftIRQPct
		c1Sum += r.CPU1SoftIRQPct
		if r.CPU0SoftIRQPct > audit.CPU0SoftIRQMax {
			audit.CPU0SoftIRQMax = r.CPU0SoftIRQPct
		}
		if r.CPU1SoftIRQPct > audit.CPU1SoftIRQMax {
			audit.CPU1SoftIRQMax = r.CPU1SoftIRQPct
		}
		ctSum += float64(r.ConntrackEntries)
		ctP95Vals = append(ctP95Vals, float64(r.ConntrackEntries))
		if r.ConntrackEntries > audit.ConntrackMax {
			audit.ConntrackMax = r.ConntrackEntries
		}
		if r.ConntrackLimit > audit.ConntrackLimit {
			audit.ConntrackLimit = r.ConntrackLimit
		}
		if r.MemAvailBytes > 0 && (exactMinMemAvail == 0 || r.MemAvailBytes < exactMinMemAvail) {
			exactMinMemAvail = r.MemAvailBytes
		}
		if r.GuardsOK >= 0 {
			guardsSamples++
			if r.GuardsOK == 1 {
				guardsOKSamples++
			}
		}
		if r.WifiRadioUp >= 0 {
			radioSamples++
			if r.WifiRadioUp == 1 {
				radioUpSamples++
			}
		}
		wifiCliSum += float64(r.WifiClientsCount)
		if r.WifiClientsCount > audit.WifiClientsMax {
			audit.WifiClientsMax = r.WifiClientsCount
		}
		if r.WifiAvgSignalDBM < 0 {
			wifiSigMedVals = append(wifiSigMedVals, r.WifiAvgSignalDBM)
		}
		if r.WifiMinSignalDBM < 0 && (!hasWifiSigMin || r.WifiMinSignalDBM < audit.WifiSignalMinDBM) {
			audit.WifiSignalMinDBM = r.WifiMinSignalDBM
			hasWifiSigMin = true
		}
		if r.TempC > 0 {
			tempSum += r.TempC
			tempWeight += 1
		}
		if r.TempC > audit.TempMaxC {
			audit.TempMaxC = r.TempC
		}
	}

	if wSum > 0 {
		audit.CPU0SoftIRQAvg = round1(c0Sum / wSum)
		audit.CPU1SoftIRQAvg = round1(c1Sum / wSum)
		audit.ConntrackAvg = math.Round(ctSum / wSum)
		audit.WifiClientsAvg = round1(wifiCliSum / wSum)
	}
	audit.CPU0SoftIRQMax = round1(audit.CPU0SoftIRQMax)
	audit.CPU1SoftIRQMax = round1(audit.CPU1SoftIRQMax)
	audit.ConntrackP95 = math.Round(percentileFloat(ctP95Vals, 0.95))
	if len(wifiSigMedVals) > 0 {
		audit.WifiSignalMedianDBM = round1(percentileFloat(wifiSigMedVals, 0.50))
	}
	audit.WifiSignalMinDBM = round1(audit.WifiSignalMinDBM)
	if tempWeight > 0 {
		audit.TempAvgC = round1(tempSum / tempWeight)
	}
	audit.TempMaxC = round1(audit.TempMaxC)

	if exactMinMemAvail > 0 {
		audit.MinMemAvailBytes = exactMinMemAvail
	} else if hasSnap && snap.MemAvailBytes > 0 && audit.MinMemAvailBytes == 0 {
		audit.MinMemAvailBytes = snap.MemAvailBytes
	}

	if audit.HasCampusGuards {
		if guardsSamples > 0 {
			audit.GuardCompliancePct = round2(float64(guardsOKSamples) / float64(guardsSamples) * 100)
			audit.GuardComplianceSource = "samples"
		} else if hasSnap {
			if snap.ToSummary().GuardsOK {
				audit.GuardCompliancePct = 100
			} else {
				audit.GuardCompliancePct = 0
			}
			audit.GuardComplianceSource = "snapshot_fallback"
		}
	}

	if audit.HasWifiRadio {
		if radioSamples > 0 {
			audit.WifiRadioOnlinePct = round2(float64(radioUpSamples) / float64(radioSamples) * 100)
			audit.WifiRadioOnlineSource = "samples"
		} else if hasSnap {
			if snap.WifiRadioUp == 1 {
				audit.WifiRadioOnlinePct = 100
			} else {
				audit.WifiRadioOnlinePct = 0
			}
			audit.WifiRadioOnlineSource = "snapshot_fallback"
		}
	}

	return audit, nil
}

func buildProbeAudits(ctx context.Context, st *store.Store, fromTS, toTS int64) ([]ProbeAudit, error) {
	monitors, err := st.ListMonitors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ProbeAudit, 0, len(monitors))
	for _, m := range monitors {
		res, err := st.QueryMonitorResultsInRange(ctx, m.ID, fromTS, toTS)
		if err != nil {
			return nil, err
		}
		pa := ProbeAudit{
			MonitorID:    m.ID,
			Name:         m.Name,
			Type:         m.Type,
			Target:       m.Target,
			StatusNow:    m.Status,
			ChecksTotal:  len(res),
			HasTLS:       m.TLSExpiryAt > 0,
			TLSDaysLeft:  m.TLSDaysLeft,
			CertWarnDays: m.Config.EffectiveCertWarnDays(),
		}
		if pa.HasTLS && pa.TLSDaysLeft <= pa.CertWarnDays {
			pa.CertExpiring = true
		}
		var latSum float64
		lats := make([]float64, 0, len(res))
		for _, r := range res {
			if r.OK {
				pa.ChecksOK++
			}
			if r.LatencyMS > 0 {
				latSum += float64(r.LatencyMS)
				lats = append(lats, float64(r.LatencyMS))
			}
		}
		if pa.ChecksTotal > 0 {
			pa.UptimeSLAPct = round2(float64(pa.ChecksOK) / float64(pa.ChecksTotal) * 100)
		}
		if len(lats) > 0 {
			pa.AvgLatencyMS = round1(latSum / float64(len(lats)))
			pa.P95LatencyMS = round1(percentileFloat(lats, 0.95))
		}
		out = append(out, pa)
	}
	return out, nil
}

func buildIncidentAudit(
	ctx context.Context,
	st *store.Store,
	fromTS, toTS int64,
	scope string,
	selectedHostIDs map[string]bool,
	includeProbes bool,
) (IncidentAudit, error) {
	incs, err := st.ListIncidentsInRange(ctx, fromTS, toTS)
	if err != nil {
		return IncidentAudit{}, err
	}

	audit := IncidentAudit{
		TopEntities: make([]TopAlertItem, 0),
		TopRules:    make([]TopAlertItem, 0),
		KeyEvents:   make([]IncidentBrief, 0),
	}

	entityCounts := make(map[string]*TopAlertItem)
	ruleCounts := make(map[string]*TopAlertItem)
	var mttrSum int64
	var mttrCount int

	for _, inc := range incs {
		if !incidentMatchesScope(inc, scope, selectedHostIDs, includeProbes) {
			continue
		}
		audit.Total++
		if inc.Severity == store.SeverityCritical {
			audit.Critical++
		} else {
			audit.Warning++
		}
		if inc.Status == store.IncidentStatusResolved {
			audit.Resolved++
			if inc.MTTRSec > 0 {
				mttrSum += inc.MTTRSec
				mttrCount++
			}
		} else {
			audit.Open++
		}

		eName := strings.TrimSpace(inc.EntityName)
		if eName == "" {
			eName = inc.EntityID
		}
		ec, ok := entityCounts[eName]
		if !ok {
			ec = &TopAlertItem{Name: eName}
			entityCounts[eName] = ec
		}
		ec.Count++
		if inc.Severity == store.SeverityCritical {
			ec.Critical++
		} else {
			ec.Warning++
		}

		rName := strings.TrimSpace(inc.RuleName)
		if rName == "" {
			rName = inc.RuleID
		}
		if rName != "" {
			rc, ok := ruleCounts[rName]
			if !ok {
				rc = &TopAlertItem{Name: rName}
				ruleCounts[rName] = rc
			}
			rc.Count++
			if inc.Severity == store.SeverityCritical {
				rc.Critical++
			} else {
				rc.Warning++
			}
		}

		if len(audit.KeyEvents) < 20 {
			audit.KeyEvents = append(audit.KeyEvents, IncidentBrief{
				ID:            inc.ID,
				Severity:      inc.Severity,
				Status:        inc.Status,
				EntityType:    inc.EntityType,
				EntityName:    eName,
				RuleName:      rName,
				Title:         inc.Title,
				TriggeredAt:   inc.TriggeredAt,
				ResolvedAt:    inc.ResolvedAt,
				MTTRSec:       inc.MTTRSec,
				ResolveReason: inc.ResolveReason,
			})
		}
	}

	if mttrCount > 0 {
		audit.AvgMTTRSec = mttrSum / int64(mttrCount)
	}
	audit.TopEntities = topAlertSlice(entityCounts, 5)
	audit.TopRules = topAlertSlice(ruleCounts, 5)
	return audit, nil
}

func incidentMatchesScope(inc store.Incident, scope string, selectedHostIDs map[string]bool, includeProbes bool) bool {
	if scope == "all" {
		return true
	}
	switch inc.EntityType {
	case store.EntityTypeProbe:
		return includeProbes
	case store.EntityTypeHost:
		return selectedHostIDs[inc.EntityID]
	case store.EntityTypeContainer:
		parts := strings.SplitN(inc.EntityID, ":", 2)
		return len(parts) > 0 && selectedHostIDs[parts[0]]
	default:
		return true
	}
}

func topAlertSlice(m map[string]*TopAlertItem, limit int) []TopAlertItem {
	out := make([]TopAlertItem, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].Critical != out[j].Critical {
			return out[i].Critical > out[j].Critical
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func resolveNodeRole(h store.HostOverview, snap store.RouterSnapshot) string {
	if h.Config.EffectivePromKind(h.Router) != "router" {
		return "server"
	}
	r := strings.ToLower(strings.TrimSpace(snap.Role))
	if r == "" {
		r = strings.ToLower(strings.TrimSpace(h.Config.RouterRole))
	}
	if r == "gateway" || r == "ap" {
		return r
	}
	return "generic"
}

func roleRank(role string) int {
	switch role {
	case "gateway":
		return 0
	case "ap":
		return 1
	default:
		return 2
	}
}

func percentileFloat(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	if len(cp) == 1 {
		return cp[0]
	}
	idx := p * float64(len(cp)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return cp[lo]
	}
	frac := idx - float64(lo)
	return cp[lo]*(1-frac) + cp[hi]*frac
}

func clampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
