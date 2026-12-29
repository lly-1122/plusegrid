package promscrape

import (
	"math"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

const (
	maxReasonableNetBPS = 10 * 1024 * 1024 * 1024 // 10 GB/s sanity cap against corrupt counter jumps
	minDeltaSec         = 0.5
	maxDeltaSec         = 600.0
)

type cpuCounterState struct {
	user    float64
	nice    float64
	system  float64
	idle    float64
	iowait  float64
	irq     float64
	softirq float64
	steal   float64
}

func (c cpuCounterState) total() float64 {
	return c.user + c.nice + c.system + c.idle + c.iowait + c.irq + c.softirq + c.steal
}

func (c cpuCounterState) idleAll() float64 {
	return c.idle + c.iowait
}

type hostCounterBaseline struct {
	ts              time.Time
	bootTime        float64
	uptime          float64
	cpus            map[string]cpuCounterState
	netRx           map[string]float64
	netTx           map[string]float64
	diskRead        map[string]float64
	diskWrite       map[string]float64
	procCPU         float64
	hasProcCPU      bool
	customCounters  map[string]float64
	devRx           map[string]float64
	devTx           map[string]float64
	staRx           map[string]float64
	staTx           map[string]float64
	lastMaxSoftIRQ  float64
	lastCPU0SoftIRQ float64
	lastCPU1SoftIRQ float64
	lastCores       []store.RouterCoreCPU
	lastDevRxBPS    map[string]float64
	lastDevTxBPS    map[string]float64
}

// ConvertResult holds the converted host metrics, metadata, custom metrics, and router snapshot from one scrape.
type ConvertResult struct {
	HasRateDelta     bool // false on first scrape or after reboot when counter baselines are being established
	Rebooted         bool
	DetectedPromKind string // "node" | "router" | "app"
	Meta             *store.HostMetaUpdate
	HostPoint        *store.HostMetricPoint
	Snapshot         store.RouterSnapshot
	RouterPoint      *store.RouterMetricPoint
	CustomValues     map[string]float64
}

// DetectPromKind classifies a scraped /metrics payload into "router", "node", or "app".
func DetectPromKind(ms *MetricSet, configuredRole string) string {
	role := strings.ToLower(strings.TrimSpace(configuredRole))
	if role == "gateway" || role == "ap" {
		return "router"
	}
	if ms == nil {
		return "app"
	}
	if _, ok := ms.First("campus_ua3f_up"); ok {
		return "router"
	}
	if _, ok := ms.First("campus_ttl_hl_128_ok"); ok {
		return "router"
	}
	if _, ok := ms.First("campus_wan6_keepalive_ok"); ok {
		return "router"
	}
	if _, ok := ms.First("campus_auth_ok"); ok {
		return "router"
	}
	if len(ms.Samples("wifi_radio_up")) > 0 || len(ms.Samples("wifi_station_signal_dbm")) > 0 {
		return "router"
	}
	for _, s := range ms.Samples("node_scrape_collector_success") {
		if s.Labels["collector"] == "campus_router" {
			return "router"
		}
	}
	hasNodeCPU := len(ms.Samples("node_cpu_seconds_total")) > 0
	_, hasMemTotal := ms.First("node_memory_MemTotal_bytes")
	_, hasMemFree := ms.First("node_memory_MemFree_bytes")
	if hasNodeCPU && (hasMemTotal || hasMemFree) {
		return "node"
	}
	return "app"
}

// StateTracker converts Prometheus counter/gauge scrapes into rate metrics while safely
// handling first-scrape initialization, router reboots, and 32/64-bit counter resets.
type StateTracker struct {
	mu          sync.Mutex
	baselines   map[string]*hostCounterBaseline
	macToName   map[string]string // shared LAN MAC -> friendly name cache from gateway scrapes
}

// NewStateTracker creates a new thread-safe counter baseline tracker.
func NewStateTracker() *StateTracker {
	return &StateTracker{
		baselines: make(map[string]*hostCounterBaseline),
		macToName: make(map[string]string),
	}
}

// ResetHost clears cached counter baselines for a host (e.g. when deleted or URL changed).
func (st *StateTracker) ResetHost(hostID string) {
	st.mu.Lock()
	delete(st.baselines, hostID)
	st.mu.Unlock()
}

// SeedMACNames preloads LAN MAC -> friendly name mappings from persisted snapshots (e.g. on server restart)
// so AP Wi-Fi station lists immediately show friendly names even if the AP scrapes before the gateway.
func (st *StateTracker) SeedMACNames(snaps map[string]store.RouterSnapshot) {
	if len(snaps) == 0 {
		return
	}
	st.mu.Lock()
	for _, snap := range snaps {
		for _, d := range snap.Payload.Devices {
			mac := strings.ToLower(strings.TrimSpace(d.MAC))
			if mac != "" && mac != "_other" && d.Name != "" && d.Name != d.IP && d.Name != mac {
				st.macToName[mac] = d.Name
			}
		}
	}
	st.mu.Unlock()
}

// Convert transforms parsed Prometheus metrics into PulseGrid host + router telemetry using whole-second timestamp.
func (st *StateTracker) Convert(host store.Host, ms *MetricSet, nowUnix int64, scrapeMS int64) ConvertResult {
	return st.ConvertAt(host, ms, time.Unix(nowUnix, 0), scrapeMS)
}

// ConvertAt transforms parsed Prometheus metrics using an exact sub-second timestamp for accurate rate deltas.
func (st *StateTracker) ConvertAt(host store.Host, ms *MetricSet, now time.Time, scrapeMS int64) ConvertResult {
	st.mu.Lock()
	defer st.mu.Unlock()

	nowUnix := now.Unix()
	prev := st.baselines[host.ID]

	// 1. Parse current CPU counters per core
	currCPUs := make(map[string]cpuCounterState)
	for _, s := range ms.Samples("node_cpu_seconds_total") {
		cpuName := s.Labels["cpu"]
		mode := s.Labels["mode"]
		if cpuName == "" || mode == "" {
			continue
		}
		cs := currCPUs[cpuName]
		switch mode {
		case "user":
			cs.user = s.Value
		case "nice":
			cs.nice = s.Value
		case "system":
			cs.system = s.Value
		case "idle":
			cs.idle = s.Value
		case "iowait":
			cs.iowait = s.Value
		case "irq":
			cs.irq = s.Value
		case "softirq":
			cs.softirq = s.Value
		case "steal":
			cs.steal = s.Value
		}
		currCPUs[cpuName] = cs
	}

	// 2. Parse network device counters
	currNetRx := make(map[string]float64)
	currNetTx := make(map[string]float64)
	for _, s := range ms.Samples("node_network_receive_bytes_total") {
		if dev := s.Labels["device"]; dev != "" {
			currNetRx[dev] = s.Value
		}
	}
	for _, s := range ms.Samples("node_network_transmit_bytes_total") {
		if dev := s.Labels["device"]; dev != "" {
			currNetTx[dev] = s.Value
		}
	}

	// 3. Boot time & uptime (used for reboot detection)
	bootTime, hasBoot := ms.First("node_boot_time_seconds")
	uptimeSec, hasUptime := ms.First("node_uptime_seconds")
	if !hasUptime && hasBoot && bootTime > 0 {
		nodeTime, hasNodeTime := ms.First("node_time_seconds")
		refNow := float64(nowUnix)
		if hasNodeTime && nodeTime > bootTime {
			refNow = nodeTime
		}
		if refNow > bootTime {
			uptimeSec = refNow - bootTime
		}
	}
	if uptimeSec < 0 {
		uptimeSec = 0
	}

	// Detect router reboot or counter epoch reset
	rebooted := false
	dtSec := 0.0
	if prev != nil {
		dtSec = now.Sub(prev.ts).Seconds()
		if hasBoot && prev.bootTime > 0 && math.Abs(bootTime-prev.bootTime) > 2.0 {
			rebooted = true
		} else if uptimeSec > 0 && prev.uptime > 10 && uptimeSec+5 < prev.uptime {
			rebooted = true
		}
	}

	tooSoon := prev != nil && !rebooted && dtSec < minDeltaSec
	validDelta := prev != nil && !rebooted && dtSec >= minDeltaSec && dtSec <= maxDeltaSec

	// 4. Compute CPU utilization & per-core softirq %
	cpuKeys := make([]string, 0, len(currCPUs))
	for k := range currCPUs {
		cpuKeys = append(cpuKeys, k)
	}
	sort.Strings(cpuKeys)

	var totalCPUPct float64
	var maxSoftIRQPct float64
	var cpu0Pct, cpu1Pct float64
	var cpu0SoftIRQ, cpu1SoftIRQ float64
	cores := make([]store.RouterCoreCPU, 0, len(cpuKeys))

	if validDelta && len(cpuKeys) > 0 {
		var sumTotalDelta, sumIdleDelta float64
		for idx, k := range cpuKeys {
			cur := currCPUs[k]
			p, ok := prev.cpus[k]
			core := store.RouterCoreCPU{CPU: k}
			if ok {
				dTotal := cur.total() - p.total()
				dIdle := cur.idleAll() - p.idleAll()
				dUser := (cur.user + cur.nice) - (p.user + p.nice)
				dSys := cur.system - p.system
				dIRQ := cur.irq - p.irq
				dSoft := cur.softirq - p.softirq

				// Guard against counter reset/negative delta on individual CPU
				if dTotal > 0 && dIdle >= 0 && dSoft >= 0 && dUser >= 0 && dSys >= 0 {
					sumTotalDelta += dTotal
					sumIdleDelta += dIdle
					core.UsagePct = round1(clampPct((dTotal - dIdle) / dTotal * 100))
					core.UserPct = round1(clampPct(dUser / dTotal * 100))
					core.SystemPct = round1(clampPct(dSys / dTotal * 100))
					if dIRQ >= 0 {
						core.IRQpct = round1(clampPct(dIRQ / dTotal * 100))
					}
					core.SoftIRQPct = round1(clampPct(dSoft / dTotal * 100))
				}
			}
			if core.SoftIRQPct > maxSoftIRQPct {
				maxSoftIRQPct = core.SoftIRQPct
			}
			if idx == 0 {
				cpu0Pct = core.UsagePct
				cpu0SoftIRQ = core.SoftIRQPct
			} else if idx == 1 {
				cpu1Pct = core.UsagePct
				cpu1SoftIRQ = core.SoftIRQPct
			}
			cores = append(cores, core)
		}
		if sumTotalDelta > 0 {
			totalCPUPct = round1(clampPct((sumTotalDelta - sumIdleDelta) / sumTotalDelta * 100))
		}
	} else if tooSoon && len(prev.lastCores) > 0 {
		// Preserve last valid SoftIRQ / per-core rates on rapid (<0.5s) back-to-back scrapes
		maxSoftIRQPct = prev.lastMaxSoftIRQ
		cpu0SoftIRQ = prev.lastCPU0SoftIRQ
		cpu1SoftIRQ = prev.lastCPU1SoftIRQ
		cores = append(cores, prev.lastCores...)
	} else {
		for _, k := range cpuKeys {
			cores = append(cores, store.RouterCoreCPU{CPU: k})
		}
	}

	// 5. Real Available Memory (MemTotal - MemAvailable)
	memTotalF, _ := ms.First("node_memory_MemTotal_bytes")
	memAvailF, hasAvail := ms.First("node_memory_MemAvailable_bytes")
	if !hasAvail {
		memFree, _ := ms.First("node_memory_MemFree_bytes")
		buffers, _ := ms.First("node_memory_Buffers_bytes")
		cached, _ := ms.First("node_memory_Cached_bytes")
		memAvailF = memFree + buffers + cached
	}
	if memAvailF < 0 {
		memAvailF = 0
	}
	if memAvailF > memTotalF {
		memAvailF = memTotalF
	}
	memUsedF := memTotalF - memAvailF
	memPct := 0.0
	if memTotalF > 0 {
		memPct = round1(clampPct(memUsedF / memTotalF * 100))
	}

	swapTotalF, _ := ms.First("node_memory_SwapTotal_bytes")
	swapFreeF, _ := ms.First("node_memory_SwapFree_bytes")
	swapPct := 0.0
	if swapTotalF > 0 && swapTotalF >= swapFreeF {
		swapPct = round1(clampPct((swapTotalF - swapFreeF) / swapTotalF * 100))
	}

	// 5b. Resolve effective Prometheus target kind (router | node | app)
	detectedKind := DetectPromKind(ms, host.Config.RouterRole)
	effectiveKind := strings.ToLower(strings.TrimSpace(host.Config.PromKind))
	if effectiveKind != "node" && effectiveKind != "router" && effectiveKind != "app" {
		if effectiveKind == "" {
			// Legacy empty PromKind preserves router behavior when router signals exist, else falls back cleanly.
			effectiveKind = detectedKind
		} else {
			effectiveKind = detectedKind
		}
	}

	// 5c. Filesystem capacity & disk I/O throughput (for Linux node_exporter and OpenWrt /overlay)
	diskTotalF, diskUsedF, diskPct := extractFilesystemUsage(ms, effectiveKind)
	currDiskRead := extractDiskCounters(ms.Samples("node_disk_read_bytes_total"))
	currDiskWrite := extractDiskCounters(ms.Samples("node_disk_written_bytes_total"))
	diskReadBPS, diskWriteBPS := 0.0, 0.0
	if validDelta {
		for dev, cur := range currDiskRead {
			if p, ok := prev.diskRead[dev]; ok {
				diskReadBPS += safeCounterRate(p, cur, dtSec)
			}
		}
		for dev, cur := range currDiskWrite {
			if p, ok := prev.diskWrite[dev]; ok {
				diskWriteBPS += safeCounterRate(p, cur, dtSec)
			}
		}
	}

	// 5d. Standard process/runtime metrics fallback for app/custom exporters (when node_* is absent)
	procCPUVal, hasProcCPU := ms.First("process_cpu_seconds_total")
	if len(cpuKeys) == 0 && hasProcCPU && validDelta && prev.hasProcCPU {
		rate := safeCustomCounterRate(prev.procCPU, procCPUVal, dtSec)
		totalCPUPct = round1(clampPct(rate * 100))
	}
	if memTotalF == 0 {
		if rss, ok := ms.First("process_resident_memory_bytes"); ok && rss > 0 {
			memUsedF = rss
		}
	}
	if uptimeSec == 0 {
		if startSec, ok := ms.First("process_start_time_seconds"); ok && startSec > 0 && float64(nowUnix) > startSec {
			uptimeSec = float64(nowUnix) - startSec
		}
	}

	// 6. Load average, Conntrack, Temperature, Processes/FDs/Goroutines
	load1, _ := ms.First("node_load1")
	load5, _ := ms.First("node_load5")
	load15, _ := ms.First("node_load15")
	ctEntriesF, _ := ms.First("node_nf_conntrack_entries")
	ctLimitF, _ := ms.First("node_nf_conntrack_entries_limit")
	tempC, hasTemp := ms.First("router_temperature_celsius")
	if !hasTemp {
		if t2, ok := ms.First("node_thermal_zone_temp"); ok {
			tempC = t2
		}
	}
	tempC = round1(tempC)

	procsTotalF := 0.0
	if openFDs, ok := ms.First("process_open_fds"); ok && openFDs >= 0 {
		procsTotalF = openFDs
	}
	procsRunningF, hasProcsRunning := ms.First("node_procs_running_total")
	if !hasProcsRunning {
		if gr, ok := ms.First("go_goroutines"); ok && gr >= 0 {
			procsRunningF = gr
		}
	}

	// 6b. Extract user-selected custom Prometheus metrics (up to 6)
	currCustomCounters := make(map[string]float64)
	customValues := make(map[string]float64)
	hasCustomCounterSpec := false
	for _, spec := range store.NormalizeCustomMetrics(host.Config.CustomMetrics) {
		val, matched := aggregateCustomMetric(ms, spec)
		if !matched {
			continue
		}
		if spec.Kind == "counter" {
			hasCustomCounterSpec = true
			currCustomCounters[spec.Key] = val
			if validDelta && prev.customCounters != nil {
				if p, ok := prev.customCounters[spec.Key]; ok {
					customValues[spec.Key] = round3(safeCustomCounterRate(p, val, dtSec))
				}
			}
		} else {
			customValues[spec.Key] = round3(val)
		}
	}

	// 7. Determine router role (gateway vs ap vs generic) & detect collector failure
	campusCollectorFailed := false
	for _, s := range ms.Samples("node_scrape_collector_success") {
		if s.Labels["collector"] == "campus_router" && s.Value < 0.5 {
			campusCollectorFailed = true
			break
		}
	}

	ua3fVal, hasUA3F := ms.First("campus_ua3f_up")
	ua3fTCVal, hasUA3FTC := ms.First("campus_ua3f_tc_ebpf_up")
	ttlVal, hasTTL := ms.First("campus_ttl_hl_128_ok")
	wan6Val, hasWan6 := ms.First("campus_wan6_keepalive_ok")
	wan6FailF, _ := ms.First("campus_wan6_fail_count")
	authVal, hasAuth := ms.First("campus_auth_ok")
	hasCampusGuards := hasUA3F || hasTTL || hasWan6 || hasAuth || campusCollectorFailed

	scrapeErr := ""
	if campusCollectorFailed {
		scrapeErr = "campus_router collector failed"
	}

	wifiRadioSamples := ms.Samples("wifi_radio_up")
	hasWifi := len(wifiRadioSamples) > 0

	role := strings.ToLower(strings.TrimSpace(host.Config.RouterRole))
	if role == "" {
		if hasCampusGuards {
			role = "gateway"
		} else if hasWifi {
			role = "ap"
		} else {
			role = "generic"
		}
	}

	// 8. Select primary WAN / uplink interface & compute safe byte rates
	wanIface := selectWanInterface(host.Config.WanInterface, role, currNetRx)
	netRxBPS, netTxBPS := 0.0, 0.0
	if validDelta && wanIface != "" {
		if curRx, ok := currNetRx[wanIface]; ok {
			if pRx, pok := prev.netRx[wanIface]; pok {
				netRxBPS = safeCounterRate(pRx, curRx, dtSec)
			}
		}
		if curTx, ok := currNetTx[wanIface]; ok {
			if pTx, pok := prev.netTx[wanIface]; pok {
				netTxBPS = safeCounterRate(pTx, curTx, dtSec)
			}
		}
		// On a wireless AP's client-facing radio interface (e.g. phy1-ap0 / wlan0),
		// kernel TX is downlink (AP -> clients = download ↓) and kernel RX is uplink
		// (clients -> AP = upload ↑). Normalize so ↓/↑ aligns with gateway WAN semantics.
		if role == "ap" && isAPDownstreamIface(wanIface) {
			netRxBPS, netTxBPS = netTxBPS, netRxBPS
		}
	}

	// 9. Campus Guards & Per-device traffic
	var guards *store.RouterCampusGuards
	ua3fInt, ua3fTCInt, ttlInt, wan6Int, authInt := -1, -1, -1, -1, -1
	if hasCampusGuards {
		guards = &store.RouterCampusGuards{
			UA3FUp:          hasUA3F && ua3fVal >= 0.5,
			UA3FTCEBPFUp:    hasUA3FTC && ua3fTCVal >= 0.5,
			TTLHL128OK:      hasTTL && ttlVal >= 0.5,
			Wan6KeepaliveOK: hasWan6 && wan6Val >= 0.5,
			Wan6FailCount:   int(wan6FailF),
			CampusAuthOK:    hasAuth && authVal >= 0.5,
		}
		if v, ok := ms.First("campus_ttl_rewrite_packets_total"); ok && v >= 0 {
			guards.TTLRewritePackets = uint64(v)
		}
		if v, ok := ms.First("campus_hl_rewrite_packets_total"); ok && v >= 0 {
			guards.HLRewritePackets = uint64(v)
		}
		if v, ok := ms.First("campus_devices_tracked_count"); ok && v >= 0 {
			guards.DevicesTrackedCount = int(v)
		}
		if hasUA3F {
			ua3fInt = boolInt(guards.UA3FUp)
		} else if campusCollectorFailed {
			ua3fInt = 0
		}
		if hasUA3FTC {
			ua3fTCInt = boolInt(guards.UA3FTCEBPFUp)
		} else if campusCollectorFailed {
			ua3fTCInt = 0
		}
		if hasTTL {
			ttlInt = boolInt(guards.TTLHL128OK)
		} else if campusCollectorFailed {
			ttlInt = 0
		}
		if hasWan6 {
			wan6Int = boolInt(guards.Wan6KeepaliveOK)
		} else if campusCollectorFailed {
			wan6Int = 0
		}
		if hasAuth {
			authInt = boolInt(guards.CampusAuthOK)
		} else if campusCollectorFailed {
			authInt = 0
		}
	}

	currDevRx := make(map[string]float64)
	currDevTx := make(map[string]float64)
	devMap := make(map[string]*store.RouterDeviceTraffic)
	for _, s := range ms.Samples("campus_device_rx_bytes_total") {
		mac := strings.ToLower(strings.TrimSpace(s.Labels["mac"]))
		if mac == "" {
			continue
		}
		d := ensureDev(devMap, mac, s.Labels["ip"], s.Labels["name"])
		if s.Value >= 0 {
			d.RxBytesTotal = uint64(s.Value)
			currDevRx[mac] = s.Value
			if validDelta {
				if p, ok := prev.devRx[mac]; ok {
					d.RxBPS = safeCounterRate(p, s.Value, dtSec)
				}
			} else if tooSoon && prev.lastDevRxBPS != nil {
				d.RxBPS = prev.lastDevRxBPS[mac]
			}
		}
	}
	for _, s := range ms.Samples("campus_device_tx_bytes_total") {
		mac := strings.ToLower(strings.TrimSpace(s.Labels["mac"]))
		if mac == "" {
			continue
		}
		d := ensureDev(devMap, mac, s.Labels["ip"], s.Labels["name"])
		if s.Value >= 0 {
			d.TxBytesTotal = uint64(s.Value)
			currDevTx[mac] = s.Value
			if validDelta {
				if p, ok := prev.devTx[mac]; ok {
					d.TxBPS = safeCounterRate(p, s.Value, dtSec)
				}
			} else if tooSoon && prev.lastDevTxBPS != nil {
				d.TxBPS = prev.lastDevTxBPS[mac]
			}
		}
	}
	devices := make([]store.RouterDeviceTraffic, 0, len(devMap))
	for _, d := range devMap {
		if d.MAC != "" && d.MAC != "_other" && d.Name != "" && d.Name != d.IP && d.Name != d.MAC {
			st.macToName[d.MAC] = d.Name
		}
		devices = append(devices, *d)
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].MAC == "_other" {
			return false
		}
		if devices[j].MAC == "_other" {
			return true
		}
		ti := devices[i].RxBytesTotal + devices[i].TxBytesTotal
		tj := devices[j].RxBytesTotal + devices[j].TxBytesTotal
		return ti > tj
	})

	// 9b. Per-host Conntrack counts from campus_router collector
	ctLANTotalF, _ := ms.First("campus_conntrack_lan_total")
	ctHostMap := make(map[string]*store.RouterConntrackHost)
	ensureCTHost := func(mac, ip, name string) *store.RouterConntrackHost {
		lm := strings.ToLower(strings.TrimSpace(mac))
		key := lm
		if key == "" {
			key = "ip:" + strings.ToLower(strings.TrimSpace(ip))
		}
		if cur, ok := ctHostMap[key]; ok {
			if cur.IP == "" && ip != "" {
				cur.IP = ip
			}
			if (cur.Name == "" || cur.Name == cur.IP) && name != "" {
				cur.Name = name
			}
			return cur
		}
		ch := &store.RouterConntrackHost{
			MAC:  lm,
			IP:   strings.TrimSpace(ip),
			Name: strings.TrimSpace(name),
		}
		if ch.Name == "" {
			if ch.IP != "" {
				ch.Name = ch.IP
			} else {
				ch.Name = lm
			}
		}
		ctHostMap[key] = ch
		return ch
	}
	for _, s := range ms.Samples("campus_conntrack_host_entries") {
		mac := s.Labels["mac"]
		ip := s.Labels["ip"]
		if mac == "" && ip == "" {
			continue
		}
		if s.Value >= 0 {
			ensureCTHost(mac, ip, s.Labels["name"]).Entries = int(s.Value)
		}
	}
	for _, s := range ms.Samples("campus_conntrack_host_unreplied") {
		mac := s.Labels["mac"]
		ip := s.Labels["ip"]
		if mac == "" && ip == "" {
			continue
		}
		if s.Value >= 0 {
			ensureCTHost(mac, ip, s.Labels["name"]).Unreplied = int(s.Value)
		}
	}
	ctHosts := make([]store.RouterConntrackHost, 0, len(ctHostMap))
	for _, ch := range ctHostMap {
		if ch.MAC != "" && ch.MAC != "_other" && ch.Name != "" && ch.Name != ch.IP && ch.Name != ch.MAC {
			st.macToName[ch.MAC] = ch.Name
		}
		ctHosts = append(ctHosts, *ch)
	}
	sort.Slice(ctHosts, func(i, j int) bool {
		if ctHosts[i].MAC == "_other" {
			return false
		}
		if ctHosts[j].MAC == "_other" {
			return true
		}
		if ctHosts[i].Entries != ctHosts[j].Entries {
			return ctHosts[i].Entries > ctHosts[j].Entries
		}
		return ctHosts[i].Name < ctHosts[j].Name
	})

	// 10. 5G Wi-Fi Radios & Stations
	radioMap := make(map[string]*store.RouterWifiRadio)
	wifiRadioUpInt := -1
	totalWifiClients := 0
	for _, s := range wifiRadioSamples {
		dev := s.Labels["device"]
		if dev == "" {
			continue
		}
		up := s.Value >= 0.5
		r := &store.RouterWifiRadio{
			Device: dev,
			SSID:   s.Labels["ssid"],
			HWMode: s.Labels["hwmode"],
			HTMode: s.Labels["htmode"],
			Up:     up,
		}
		radioMap[dev] = r
		if wifiRadioUpInt == -1 {
			wifiRadioUpInt = boolInt(up)
		} else if !up {
			wifiRadioUpInt = 0
		}
	}
	for _, s := range ms.Samples("wifi_radio_channel") {
		if r, ok := radioMap[s.Labels["device"]]; ok {
			r.Channel = int(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_radio_frequency_mhz") {
		if r, ok := radioMap[s.Labels["device"]]; ok {
			r.FrequencyMHz = int(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_radio_noise_dbm") {
		if r, ok := radioMap[s.Labels["device"]]; ok {
			r.NoiseDBM = int(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_radio_txpower_dbm") {
		if r, ok := radioMap[s.Labels["device"]]; ok {
			r.TxPowerDBM = int(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_radio_clients_count") {
		if r, ok := radioMap[s.Labels["device"]]; ok {
			r.ClientsCount = int(s.Value)
			totalWifiClients += r.ClientsCount
		}
	}
	radios := make([]store.RouterWifiRadio, 0, len(radioMap))
	for _, r := range radioMap {
		radios = append(radios, *r)
	}
	sort.Slice(radios, func(i, j int) bool { return radios[i].Device < radios[j].Device })

	currStaRx := make(map[string]float64)
	currStaTx := make(map[string]float64)
	staMap := make(map[string]*store.RouterWifiStation)
	ensureSta := func(dev, mac string) *store.RouterWifiStation {
		lm := strings.ToLower(strings.TrimSpace(mac))
		key := dev + "|" + lm
		if cur, ok := staMap[key]; ok {
			return cur
		}
		s := &store.RouterWifiStation{
			Device: dev,
			MAC:    lm,
			Name:   st.macToName[lm],
		}
		staMap[key] = s
		return s
	}
	for _, s := range ms.Samples("wifi_station_signal_dbm") {
		if s.Labels["mac"] != "" {
			ensureSta(s.Labels["device"], s.Labels["mac"]).SignalDBM = int(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_station_signal_avg_dbm") {
		if s.Labels["mac"] != "" {
			ensureSta(s.Labels["device"], s.Labels["mac"]).SignalAvgDBM = int(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_station_noise_dbm") {
		if s.Labels["mac"] != "" {
			ensureSta(s.Labels["device"], s.Labels["mac"]).NoiseDBM = int(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_station_tx_bitrate_bps") {
		if s.Labels["mac"] != "" {
			ensureSta(s.Labels["device"], s.Labels["mac"]).TxBitrateBPS = s.Value
		}
	}
	for _, s := range ms.Samples("wifi_station_rx_bitrate_bps") {
		if s.Labels["mac"] != "" {
			ensureSta(s.Labels["device"], s.Labels["mac"]).RxBitrateBPS = s.Value
		}
	}
	for _, s := range ms.Samples("wifi_station_connected_seconds") {
		if s.Labels["mac"] != "" {
			ensureSta(s.Labels["device"], s.Labels["mac"]).ConnectedSec = int64(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_station_inactive_ms") {
		if s.Labels["mac"] != "" {
			ensureSta(s.Labels["device"], s.Labels["mac"]).InactiveMS = int64(s.Value)
		}
	}
	for _, s := range ms.Samples("wifi_station_rx_bytes_total") {
		if s.Labels["mac"] != "" && s.Value >= 0 {
			sta := ensureSta(s.Labels["device"], s.Labels["mac"])
			sta.RxBytesTotal = uint64(s.Value)
			currStaRx[sta.MAC] = s.Value
			if validDelta {
				if p, ok := prev.staRx[sta.MAC]; ok {
					sta.RxBPS = safeCounterRate(p, s.Value, dtSec)
				}
			}
		}
	}
	for _, s := range ms.Samples("wifi_station_tx_bytes_total") {
		if s.Labels["mac"] != "" && s.Value >= 0 {
			sta := ensureSta(s.Labels["device"], s.Labels["mac"])
			sta.TxBytesTotal = uint64(s.Value)
			currStaTx[sta.MAC] = s.Value
			if validDelta {
				if p, ok := prev.staTx[sta.MAC]; ok {
					sta.TxBPS = safeCounterRate(p, s.Value, dtSec)
				}
			}
		}
	}

	stations := make([]store.RouterWifiStation, 0, len(staMap))
	var sigSum float64
	var sigMin float64
	sigCount := 0
	for _, sta := range staMap {
		if sta.SignalDBM < 0 {
			sigSum += float64(sta.SignalDBM)
			if sigCount == 0 || float64(sta.SignalDBM) < sigMin {
				sigMin = float64(sta.SignalDBM)
			}
			sigCount++
		}
		stations = append(stations, *sta)
	}
	sort.Slice(stations, func(i, j int) bool {
		return stations[i].SignalDBM > stations[j].SignalDBM // strongest signal first
	})
	avgSig := 0.0
	if sigCount > 0 {
		avgSig = round1(sigSum / float64(sigCount))
	}
	if totalWifiClients == 0 && len(stations) > 0 {
		totalWifiClients = len(stations)
	}

	// 11. Update counter baseline for next scrape (do NOT clobber baseline on rapid <0.5s scrapes)
	if !tooSoon {
		devRxRates := make(map[string]float64, len(devMap))
		devTxRates := make(map[string]float64, len(devMap))
		for mac, d := range devMap {
			devRxRates[mac] = d.RxBPS
			devTxRates[mac] = d.TxBPS
		}
		coresCopy := append([]store.RouterCoreCPU(nil), cores...)
		st.baselines[host.ID] = &hostCounterBaseline{
			ts:              now,
			bootTime:        bootTime,
			uptime:          uptimeSec,
			cpus:            currCPUs,
			netRx:           currNetRx,
			netTx:           currNetTx,
			diskRead:        currDiskRead,
			diskWrite:       currDiskWrite,
			procCPU:         procCPUVal,
			hasProcCPU:      hasProcCPU,
			customCounters:  currCustomCounters,
			devRx:           currDevRx,
			devTx:           currDevTx,
			staRx:           currStaRx,
			staTx:           currStaTx,
			lastMaxSoftIRQ:  maxSoftIRQPct,
			lastCPU0SoftIRQ: cpu0SoftIRQ,
			lastCPU1SoftIRQ: cpu1SoftIRQ,
			lastCores:       coresCopy,
			lastDevRxBPS:    devRxRates,
			lastDevTxBPS:    devTxRates,
		}
	}

	// 12. Build HostMetaUpdate from node_uname_info + node_os_info + scrape URL host
	meta := buildHostMeta(host, ms, len(cpuKeys), uint64(memTotalF), uint64(diskTotalF), role, effectiveKind)

	// 13. Build RouterSnapshot
	snap := store.RouterSnapshot{
		HostID:           host.ID,
		TS:               nowUnix,
		Role:             role,
		ScrapeMS:         scrapeMS,
		ScrapeError:      scrapeErr,
		CPUSoftIRQPct:    maxSoftIRQPct,
		CPU0SoftIRQPct:   cpu0SoftIRQ,
		CPU1SoftIRQPct:   cpu1SoftIRQ,
		MemAvailBytes:    uint64(memAvailF),
		ConntrackEntries: int(ctEntriesF),
		ConntrackLimit:   int(ctLimitF),
		HasCampusGuards:  hasCampusGuards,
		UA3FUp:           ua3fInt,
		UA3FTCEBPFUp:     ua3fTCInt,
		TTLHL128OK:       ttlInt,
		Wan6KeepaliveOK:  wan6Int,
		Wan6FailCount:    int(wan6FailF),
		CampusAuthOK:     authInt,
		WifiClientsCount: totalWifiClients,
		WifiRadioUp:      wifiRadioUpInt,
		Payload: store.RouterSnapshotPayload{
			WanInterface:      wanIface,
			TempC:             tempC,
			Cores:             cores,
			CampusGuards:      guards,
			Devices:           devices,
			WifiRadios:        radios,
			WifiStations:      stations,
			ConntrackLANTotal: int(ctLANTotalF),
			ConntrackHosts:    ctHosts,
		},
	}

	// Pure gauge app exporters have no CPU or counter baselines to warm up; emit immediately on first scrape.
	pureGaugeApp := effectiveKind == "app" && len(cpuKeys) == 0 && !hasProcCPU && !hasCustomCounterSpec
	emitHostPoint := validDelta || pureGaugeApp

	res := ConvertResult{
		HasRateDelta:     validDelta || pureGaugeApp,
		Rebooted:         rebooted,
		DetectedPromKind: detectedKind,
		Meta:             meta,
		Snapshot:         snap,
		CustomValues:     customValues,
	}

	// Only emit time-series rate points when we have a valid counter delta (or pure gauge app exporter).
	if emitHostPoint {
		res.HostPoint = &store.HostMetricPoint{
			HostID:         host.ID,
			TS:             nowUnix,
			CPUPct:         totalCPUPct,
			MemPct:         memPct,
			MemUsedBytes:   uint64(memUsedF),
			MemTotalBytes:  uint64(memTotalF),
			SwapPct:        swapPct,
			DiskPct:        diskPct,
			DiskUsedBytes:  uint64(diskUsedF),
			DiskTotalBytes: uint64(diskTotalF),
			DiskReadBPS:    math.Round(diskReadBPS),
			DiskWriteBPS:   math.Round(diskWriteBPS),
			NetRxBPS:       math.Round(netRxBPS),
			NetTxBPS:       math.Round(netTxBPS),
			Load1:          round2(load1),
			Load5:          round2(load5),
			Load15:         round2(load15),
			UptimeSec:      uint64(uptimeSec),
			ProcsTotal:     int(procsTotalF),
			ProcsRunning:   int(procsRunningF),
			TempC:          tempC,
		}
		if effectiveKind == "router" {
			guardsOKInt := -1
			if hasCampusGuards {
				if ua3fInt == 0 || ttlInt == 0 || wan6Int == 0 || authInt == 0 {
					guardsOKInt = 0
				} else {
					guardsOKInt = 1
				}
			}
			res.RouterPoint = &store.RouterMetricPoint{
				HostID:           host.ID,
				TS:               nowUnix,
				CPU0Pct:          cpu0Pct,
				CPU1Pct:          cpu1Pct,
				CPU0SoftIRQPct:   cpu0SoftIRQ,
				CPU1SoftIRQPct:   cpu1SoftIRQ,
				ConntrackEntries: int(ctEntriesF),
				ConntrackLimit:   int(ctLimitF),
				WifiClientsCount: totalWifiClients,
				WifiAvgSignalDBM: avgSig,
				WifiMinSignalDBM: sigMin,
				TempC:            tempC,
				MemAvailBytes:    uint64(memAvailF),
				GuardsOK:         guardsOKInt,
				WifiRadioUp:      wifiRadioUpInt,
			}
		}
	}

	return res
}

func buildHostMeta(host store.Host, ms *MetricSet, cpuCores int, memTotal, diskTotal uint64, role, promKind string) *store.HostMetaUpdate {
	meta := &store.HostMetaUpdate{
		OS:             "linux",
		CPUCores:       cpuCores,
		MemTotalBytes:  memTotal,
		DiskTotalBytes: diskTotal,
		AgentVersion:   "prom-pull",
	}
	switch promKind {
	case "router":
		switch role {
		case "gateway":
			meta.Platform = "OpenWrt Gateway"
		case "ap":
			meta.Platform = "OpenWrt 5G AP"
		default:
			meta.Platform = "Network Router"
		}
	case "app":
		meta.Platform = "Prometheus App"
	default:
		meta.Platform = "Linux (node_exporter)"
		if osInfo := ms.Samples("node_os_info"); len(osInfo) > 0 {
			if pn := strings.TrimSpace(osInfo[0].Labels["pretty_name"]); pn != "" {
				meta.Platform = pn
			} else if nm := strings.TrimSpace(osInfo[0].Labels["name"]); nm != "" {
				meta.Platform = nm
			}
		}
	}

	if unameSamples := ms.Samples("node_uname_info"); len(unameSamples) > 0 {
		lbl := unameSamples[0].Labels
		if v := strings.TrimSpace(lbl["sysname"]); v != "" {
			meta.OS = strings.ToLower(v)
		}
		if v := lbl["nodename"]; v != "" {
			meta.Hostname = v
		}
		if v := lbl["machine"]; v != "" {
			meta.Arch = v
		}
		if v := lbl["release"]; v != "" {
			meta.Kernel = v
		}
	}
	if u, err := url.Parse(host.Config.ScrapeURL); err == nil && u.Hostname() != "" {
		meta.IPAddrs = []string{u.Hostname()}
	}
	return meta
}

func selectWanInterface(override, role string, netRx map[string]float64) string {
	if override != "" {
		if _, ok := netRx[override]; ok {
			return override
		}
	}
	var candidates []string
	if role == "ap" {
		candidates = []string{"phy1-ap0", "lan3", "eth0", "br-lan"}
	} else {
		candidates = []string{"eth1", "wan", "pppoe-wan", "eth0", "br-lan"}
	}
	for _, dev := range candidates {
		if _, ok := netRx[dev]; ok {
			return dev
		}
	}
	// Fallback: highest-byte non-loopback interface
	bestDev := ""
	bestVal := -1.0
	for dev, val := range netRx {
		if dev == "lo" {
			continue
		}
		if val > bestVal {
			bestVal = val
			bestDev = dev
		}
	}
	return bestDev
}

// isAPDownstreamIface returns true for client-facing wireless AP interfaces (e.g. phy1-ap0, wlan0, rax0)
// whose kernel TX/RX counters are inverted relative to a gateway WAN uplink.
func isAPDownstreamIface(iface string) bool {
	d := strings.ToLower(strings.TrimSpace(iface))
	if d == "" {
		return false
	}
	if strings.Contains(d, "-ap") {
		return true
	}
	for _, prefix := range []string{"wlan", "wl", "rax", "ath"} {
		if strings.HasPrefix(d, prefix) {
			return true
		}
	}
	return strings.HasPrefix(d, "ra") && !strings.HasPrefix(d, "rad")
}

func ensureDev(m map[string]*store.RouterDeviceTraffic, mac, ip, name string) *store.RouterDeviceTraffic {
	if d, ok := m[mac]; ok {
		if d.IP == "" && ip != "" {
			d.IP = ip
		}
		if (d.Name == "" || d.Name == d.IP) && name != "" {
			d.Name = name
		}
		return d
	}
	d := &store.RouterDeviceTraffic{
		MAC:  mac,
		IP:   ip,
		Name: name,
	}
	if d.Name == "" {
		if ip != "" {
			d.Name = ip
		} else {
			d.Name = mac
		}
	}
	m[mac] = d
	return d
}

// safeCounterRate computes a non-negative per-second rate and guards against counter wrap/reset spikes.
func safeCounterRate(prev, curr, dtSec float64) float64 {
	if dtSec < minDeltaSec || dtSec > maxDeltaSec {
		return 0
	}
	if curr < prev {
		// Counter reset or wrap: never emit negative or huge synthetic spike
		return 0
	}
	rate := (curr - prev) / dtSec
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || rate > maxReasonableNetBPS {
		return 0
	}
	return rate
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

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func safeCustomCounterRate(prev, curr, dtSec float64) float64 {
	if dtSec < minDeltaSec || dtSec > maxDeltaSec {
		return 0
	}
	if curr < prev {
		return 0
	}
	rate := (curr - prev) / dtSec
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 {
		return 0
	}
	return rate
}

var virtualFSTypes = map[string]struct{}{
	"tmpfs":       {},
	"devtmpfs":    {},
	"squashfs":    {},
	"proc":        {},
	"sysfs":       {},
	"cgroup":      {},
	"cgroup2":     {},
	"nsfs":        {},
	"autofs":      {},
	"tracefs":     {},
	"debugfs":     {},
	"securityfs":  {},
	"pstore":      {},
	"mqueue":      {},
	"hugetlbfs":   {},
	"rpc_pipefs":  {},
	"fusectl":     {},
	"configfs":    {},
	"ramfs":       {},
	"binfmt_misc": {},
	"bpf":         {},
	"devpts":      {},
}

func isIgnoredFSType(fstype, promKind string) bool {
	ft := strings.ToLower(strings.TrimSpace(fstype))
	if ft == "" {
		return false
	}
	if _, ok := virtualFSTypes[ft]; ok {
		return true
	}
	// On standard Linux hosts, overlay is usually Docker container layers rather than root disk;
	// on OpenWrt routers, /overlay is the actual writable flash partition.
	if promKind != "router" && ft == "overlay" {
		return true
	}
	return false
}

// extractFilesystemUsage reads primary filesystem capacity/usage.
// For routers it prefers /overlay then /; for Linux node_exporter it filters virtual filesystems,
// prefers /, and falls back to the largest real mounted filesystem.
func extractFilesystemUsage(ms *MetricSet, promKind string) (totalBytes, usedBytes, pct float64) {
	sizes := make(map[string]float64)
	avails := make(map[string]float64)
	for _, s := range ms.Samples("node_filesystem_size_bytes") {
		if isIgnoredFSType(s.Labels["fstype"], promKind) {
			continue
		}
		if mp := s.Labels["mountpoint"]; mp != "" && s.Value > 0 {
			sizes[mp] = s.Value
		}
	}
	for _, s := range ms.Samples("node_filesystem_avail_bytes") {
		if isIgnoredFSType(s.Labels["fstype"], promKind) {
			continue
		}
		if mp := s.Labels["mountpoint"]; mp != "" && s.Value >= 0 {
			avails[mp] = s.Value
		}
	}
	if len(avails) == 0 {
		for _, s := range ms.Samples("node_filesystem_free_bytes") {
			if isIgnoredFSType(s.Labels["fstype"], promKind) {
				continue
			}
			if mp := s.Labels["mountpoint"]; mp != "" && s.Value >= 0 {
				avails[mp] = s.Value
			}
		}
	}

	preferred := []string{"/", "/host", "/data"}
	if promKind == "router" {
		preferred = []string{"/overlay", "/"}
	}
	for _, mp := range preferred {
		sz, okSz := sizes[mp]
		av, okAv := avails[mp]
		if okSz && okAv && sz > 0 && av <= sz {
			used := sz - av
			return sz, used, round1(clampPct(used / sz * 100))
		}
	}

	// Fallback: largest real filesystem with both size and avail
	var bestSz, bestAv float64
	for mp, sz := range sizes {
		if strings.HasPrefix(mp, "/boot") || strings.HasPrefix(mp, "/snap") || strings.HasPrefix(mp, "/run") || strings.HasPrefix(mp, "/dev") {
			continue
		}
		av, okAv := avails[mp]
		if okAv && sz > bestSz && av <= sz {
			bestSz = sz
			bestAv = av
		}
	}
	if bestSz > 0 {
		used := bestSz - bestAv
		return bestSz, used, round1(clampPct(used / bestSz * 100))
	}
	return 0, 0, 0
}

// extractDiskCounters collects per-device block I/O byte counters while excluding virtual devices
// and partition duplicates when the parent whole-disk device is also present.
func extractDiskCounters(samples []Sample) map[string]float64 {
	raw := make(map[string]float64, len(samples))
	for _, s := range samples {
		dev := strings.TrimSpace(s.Labels["device"])
		if dev == "" || s.Value < 0 {
			continue
		}
		if isIgnoredBlockDevice(dev) {
			continue
		}
		raw[dev] = s.Value
	}
	if len(raw) <= 1 {
		return raw
	}
	filtered := make(map[string]float64, len(raw))
	for dev, val := range raw {
		if parent := partitionParentDevice(dev); parent != "" {
			if _, hasParent := raw[parent]; hasParent {
				continue
			}
		}
		filtered[dev] = val
	}
	return filtered
}

func isIgnoredBlockDevice(dev string) bool {
	for _, prefix := range []string{"loop", "ram", "zram", "sr", "fd", "dm-"} {
		if strings.HasPrefix(dev, prefix) {
			return true
		}
	}
	return false
}

// partitionParentDevice maps Linux partition names like sda1 -> sda, vda2 -> vda, nvme0n1p1 -> nvme0n1.
func partitionParentDevice(dev string) string {
	// NVMe / mmcblk / md partitions: <parent>p<digits>
	if idx := strings.LastIndexByte(dev, 'p'); idx > 0 && idx < len(dev)-1 {
		suffix := dev[idx+1:]
		if allDigits(suffix) && (strings.HasPrefix(dev, "nvme") || strings.HasPrefix(dev, "mmcblk") || strings.HasPrefix(dev, "md")) {
			return dev[:idx]
		}
	}
	// sdX1 / vdX1 / xvdX1 / hdX1
	for _, prefix := range []string{"sd", "vd", "xvd", "hd"} {
		if strings.HasPrefix(dev, prefix) && len(dev) > len(prefix)+1 {
			end := len(dev)
			for end > len(prefix) && dev[end-1] >= '0' && dev[end-1] <= '9' {
				end--
			}
			if end < len(dev) && end > len(prefix) {
				return dev[:end]
			}
		}
	}
	return ""
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func aggregateCustomMetric(ms *MetricSet, spec store.PromCustomMetricSpec) (float64, bool) {
	samples := ms.Samples(spec.Metric)
	if len(samples) == 0 {
		return 0, false
	}
	var sum float64
	matched := 0
	for _, s := range samples {
		if len(spec.LabelMatch) > 0 {
			ok := true
			for k, want := range spec.LabelMatch {
				if s.Labels[k] != want {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		sum += s.Value
		matched++
	}
	if matched == 0 {
		return 0, false
	}
	return sum, true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
