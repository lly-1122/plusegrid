package collector

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/process"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

// DBCollectorConfig configures local read-only openGauss / oGRAC telemetry collection.
type DBCollectorConfig struct {
	Mode         string // "auto" (default) | "off" | "opengauss" | "ograc" | "both"
	GsqlBin      string
	OgsqlBin     string
	CMSBin       string
	DBHost       string
	DBPort       int
	DBUser       string
	DBName       string
	DBPassword   string
	OgracConn    string // default "/ as sysdba"
	OgracIniPath string
	CMSIniPath   string
	DSSIniPath   string
	PGConfPath   string
	CmdTimeout   time.Duration
}

type discoveredRuntime struct {
	hasGaussDB    bool
	hasOgracd     bool
	hasCMSProc    bool
	hasDSSProc    bool
	gaussHome     string
	gaussData     string
	ogracHome     string
	ogracData     string
	cmsHome       string
	dssHome       string
	gsqlBin       string
	ogsqlBin      string
	cmsBin        string
	ogracIniPath  string
	cmsIniPath    string
	dssIniPath    string
	pgConfPath    string
	detectedPort  int
}

// CommandRunner abstracts local read-only CLI invocation for deterministic unit testing.
type CommandRunner func(ctx context.Context, bin string, args []string, extraEnv []string, stdin string) (string, error)

// DBCollector collects read-only database & oGRAC cluster telemetry and reconciles file vs runtime parameters.
type DBCollector struct {
	cfg    DBCollectorConfig
	runner CommandRunner

	mu             sync.Mutex
	everDetected   bool
	lastEngine     string
	prevTS         int64
	prevCommits    uint64
	prevRollbacks  uint64
	prevDeadlocks  uint64
	hasPrevCounter bool
}

// NewDBCollector constructs a DBCollector with safe read-only defaults.
func NewDBCollector(cfg DBCollectorConfig) *DBCollector {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = "auto"
	}
	cfg.Mode = mode
	if cfg.DBName == "" {
		cfg.DBName = "postgres"
	}
	if cfg.OgracConn == "" {
		cfg.OgracConn = "/ as sysdba"
	}
	if cfg.CmdTimeout <= 0 {
		cfg.CmdTimeout = 3500 * time.Millisecond
	}
	c := &DBCollector{
		cfg: cfg,
	}
	c.runner = defaultCommandRunner
	if mode == "opengauss" || mode == "ograc" || mode == "both" {
		c.everDetected = true
	}
	return c
}

func defaultCommandRunner(ctx context.Context, bin string, args []string, extraEnv []string, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := stdout.String()
	if err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(out)
		}
		if errMsg != "" {
			return out, fmt.Errorf("%w: %s", err, truncateStr(errMsg, 220))
		}
		return out, err
	}
	return out, nil
}

// Collect performs a bounded read-only database & oGRAC inspection.
// Returns nil when Mode=="off" or when Mode=="auto" and no database/oGRAC installation exists on this host.
func (c *DBCollector) Collect(ctx context.Context) *store.DBSnapshot {
	if c.cfg.Mode == "off" {
		return nil
	}
	started := time.Now()
	rt := c.discover(ctx)

	activeNow := rt.hasGaussDB || rt.hasOgracd || rt.hasCMSProc || rt.hasDSSProc ||
		rt.ogracIniPath != "" || rt.pgConfPath != "" || rt.cmsIniPath != "" ||
		c.cfg.Mode == "opengauss" || c.cfg.Mode == "ograc" || c.cfg.Mode == "both"

	c.mu.Lock()
	if activeNow {
		c.everDetected = true
	}
	shouldReport := c.everDetected
	c.mu.Unlock()

	if !shouldReport {
		return nil
	}

	nowTS := started.Unix()
	snap := &store.DBSnapshot{
		TS:     nowTS,
		Status: store.DBStatusDown,
		Point: store.DBMetricPoint{
			TS: nowTS,
		},
	}

	// 1. Parse local configuration files (.ini / postgresql.conf) if readable.
	fileParams := make(map[string]store.DBParamItem)
	addFileParams := func(path, category string) {
		if path == "" {
			return
		}
		rawBytes, err := os.ReadFile(path)
		if err != nil {
			return
		}
		base := filepath.Base(path)
		kvs := ParseKeyValueConfigFile(string(rawBytes))
		for k, v := range kvs {
			key := category + ":" + strings.ToUpper(k)
			fileParams[key] = store.DBParamItem{
				Name:       k,
				Category:   category,
				FileValue:  v,
				SourceFile: base,
				HasFile:    true,
				InSync:     true,
			}
		}
	}
	addFileParams(rt.ogracIniPath, "ogracd")
	addFileParams(rt.cmsIniPath, "cms")
	addFileParams(rt.dssIniPath, "dss")
	addFileParams(rt.pgConfPath, "guc")

	// 2. Collect oGRAC CMS & DSS cluster status if present or configured.
	wantOGRAC := c.cfg.Mode == "ograc" || c.cfg.Mode == "both" ||
		rt.hasOgracd || rt.hasCMSProc || rt.hasDSSProc || rt.ogracIniPath != "" || rt.cmsIniPath != "" || rt.cmsBin != ""
	var ogracInfo *store.OGRACClusterInfo
	if wantOGRAC {
		ogracInfo = c.collectOGRACCluster(ctx, rt, fileParams)
		snap.Payload.OGRAC = ogracInfo
		snap.HasOGRAC = true
		snap.Point.DSSUsedPct = ogracInfo.DiskUsagePct
		if ogracInfo.DiskReadOnlyTriggered {
			snap.ReadOnly = true
			snap.Point.ReadOnly = true
		}
	}

	// 3. Collect SQL metrics & runtime parameters (openGauss gsql and/or oGRAC ogsql/ctsql).
	var errs []string
	sqlOK := false

	tryOpenGauss := (c.cfg.Mode == "auto" || c.cfg.Mode == "opengauss" || c.cfg.Mode == "both") &&
		(rt.gsqlBin != "" && (rt.hasGaussDB || c.cfg.Mode == "opengauss" || c.cfg.Mode == "both" || rt.pgConfPath != ""))
	if tryOpenGauss {
		ogStart := time.Now()
		err := c.collectOpenGaussSQL(ctx, rt, snap, fileParams)
		if err == nil {
			sqlOK = true
			snap.Point.PingMS = float64(time.Since(ogStart).Microseconds()) / 1000.0
		} else {
			errs = append(errs, "gsql: "+err.Error())
		}
	}

	tryOGRACSQL := (c.cfg.Mode == "auto" || c.cfg.Mode == "ograc" || c.cfg.Mode == "both") &&
		(rt.ogsqlBin != "" && (rt.hasOgracd || c.cfg.Mode == "ograc" || c.cfg.Mode == "both" || rt.ogracIniPath != ""))
	if tryOGRACSQL {
		ctStart := time.Now()
		err := c.collectOGRACSQL(ctx, rt, snap, fileParams, !sqlOK)
		if err == nil {
			if !sqlOK {
				snap.Point.PingMS = float64(time.Since(ctStart).Microseconds()) / 1000.0
			}
			sqlOK = true
		} else if !sqlOK {
			errs = append(errs, "ogsql: "+err.Error())
		}
	}

	// Determine engine label & overall status.
	switch {
	case wantOGRAC && (tryOpenGauss || rt.hasGaussDB):
		snap.Engine = "openGauss + oGRAC"
	case wantOGRAC:
		snap.Engine = "oGRAC"
	case tryOpenGauss || rt.hasGaussDB || rt.pgConfPath != "":
		snap.Engine = "openGauss"
	default:
		c.mu.Lock()
		snap.Engine = c.lastEngine
		c.mu.Unlock()
		if snap.Engine == "" {
			snap.Engine = "openGauss"
		}
	}
	c.mu.Lock()
	c.lastEngine = snap.Engine
	c.mu.Unlock()

	if sqlOK {
		snap.Point.Up = true
		snap.Status = store.DBStatusUp
	} else if ogracInfo != nil && ogracInfo.OGRACDOnline && ogracInfo.DSSOnline {
		// Process & CMS confirm DB/DSS resources are ONLINE even if CLI auth wasn't configured yet.
		snap.Point.Up = true
		snap.Status = store.DBStatusUp
		if len(errs) > 0 {
			snap.ScrapeError = strings.Join(errs, "; ")
		}
	} else if rt.hasGaussDB || rt.hasOgracd {
		// Process is alive locally; if SQL client failed (e.g. credentials needed), mark degraded with clear diagnostic.
		if len(errs) > 0 {
			snap.Point.Up = true
			snap.Status = store.DBStatusDegraded
			snap.ScrapeError = strings.Join(errs, "; ")
		}
	} else {
		snap.Point.Up = false
		snap.Status = store.DBStatusDown
		if len(errs) > 0 {
			snap.ScrapeError = strings.Join(errs, "; ")
		} else {
			snap.ScrapeError = "database process not running"
		}
	}

	// Populate Role fallback from oGRAC Reformer state if SQL didn't set it.
	if snap.Role == "" && ogracInfo != nil {
		for _, res := range ogracInfo.Resources {
			if strings.EqualFold(res.Name, "db") && strings.EqualFold(res.Role, "REFORMER") {
				snap.Role = "Reformer"
				break
			}
		}
		if snap.Role == "" && ogracInfo.Detected {
			snap.Role = "Cluster Node"
		}
	}
	if snap.Role == "" {
		snap.Role = "Primary"
	}

	// Finalize sorted parameter list & drift reconciliation.
	params := make([]store.DBParamItem, 0, len(fileParams))
	for _, item := range fileParams {
		params = append(params, item)
	}
	snap.Payload.Params = params
	snap.ReconcileParamDrift()
	sort.Slice(params, func(i, j int) bool {
		// Sort drifted items first, then by category & name for effortless inspection.
		if params[i].Drift != params[j].Drift {
			return params[i].Drift
		}
		if params[i].Category != params[j].Category {
			return params[i].Category < params[j].Category
		}
		return params[i].Name < params[j].Name
	})
	// Cap serialized params at 400 (preserving all drifted + all ogracd/cms/dss + key guc params) so payload stays compact.
	if len(params) > 400 {
		params = filterTopParams(params, 400)
	}
	snap.Payload.Params = params
	snap.ReconcileParamDrift()
	snap.ScrapeMS = time.Since(started).Milliseconds()

	// Compute monotonic TPS / Deadlock rates from cumulative counters.
	c.computeRates(snap)
	return snap
}

func (c *DBCollector) computeRates(snap *store.DBSnapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()

	commits := snap.Payload.XactCommitTotal
	rollbacks := snap.Payload.XactRollbackTotal
	deadlocks := snap.Payload.DeadlocksTotal
	ts := snap.TS

	if c.hasPrevCounter && ts > c.prevTS && snap.Point.Up {
		dt := float64(ts - c.prevTS)
		if commits >= c.prevCommits {
			snap.Point.TPSCommit = round2(float64(commits-c.prevCommits) / dt)
		}
		if rollbacks >= c.prevRollbacks {
			snap.Point.TPSRollback = round2(float64(rollbacks-c.prevRollbacks) / dt)
		}
		snap.Point.QPS = round2(snap.Point.TPSCommit + snap.Point.TPSRollback)
		if deadlocks >= c.prevDeadlocks {
			snap.Point.DeadlocksDelta = int(deadlocks - c.prevDeadlocks)
		}
	}
	if snap.Point.Up && (commits > 0 || rollbacks > 0) {
		c.prevTS = ts
		c.prevCommits = commits
		c.prevRollbacks = rollbacks
		c.prevDeadlocks = deadlocks
		c.hasPrevCounter = true
	}
}

func (c *DBCollector) collectOGRACCluster(
	ctx context.Context,
	rt discoveredRuntime,
	paramMap map[string]store.DBParamItem,
) *store.OGRACClusterInfo {
	info := &store.OGRACClusterInfo{
		Detected:           true,
		CMSOnline:          rt.hasCMSProc,
		DSSOnline:          rt.hasDSSProc,
		OGRACDOnline:       rt.hasOgracd,
		ReformerNodeID:     -1,
		DiskProtectEnabled: true,
		DiskThresholdPct:   85,
		DataDir:            rt.ogracData,
		CMSHome:            rt.cmsHome,
		DSSHome:            rt.dssHome,
	}

	// Apply defaults from cms.ini if parsed
	if th, ok := paramMap["cms:_DISK_USAGE_THRESHOLD"]; ok && th.FileValue != "" {
		if v, err := strconv.ParseFloat(th.FileValue, 64); err == nil && v > 0 {
			info.DiskThresholdPct = v
		}
	}
	if pe, ok := paramMap["cms:_DISK_USAGE_PROTECT_ENABLE"]; ok && pe.FileValue != "" {
		info.DiskProtectEnabled = store.NormalizeParamComparableValue(pe.FileValue) == "true"
	}

	extraEnv := buildLibEnv(rt.cmsHome, rt.ogracHome, rt.dssHome)
	if rt.cmsBin != "" {
		cmdCtx, cancel := context.WithTimeout(ctx, c.cfg.CmdTimeout)
		out, err := c.runner(cmdCtx, rt.cmsBin, []string{"stat"}, extraEnv, "")
		cancel()
		if err == nil && strings.TrimSpace(out) != "" {
			resources, nodeCount, onlineNodes, reformerID := ParseCMSStatOutput(out)
			if len(resources) > 0 {
				info.CMSOnline = true
				info.Resources = resources
				info.NodeCount = nodeCount
				info.OnlineNodes = onlineNodes
				info.ReformerNodeID = reformerID
				dbUp := false
				dssUp := false
				for _, r := range resources {
					if strings.EqualFold(r.Name, "db") && strings.EqualFold(r.Stat, "ONLINE") {
						dbUp = true
					}
					if strings.EqualFold(r.Name, "dss") && strings.EqualFold(r.Stat, "ONLINE") {
						dssUp = true
					}
				}
				info.OGRACDOnline = dbUp
				info.DSSOnline = dssUp
			}
		}

		roCtx, roCancel := context.WithTimeout(ctx, c.cfg.CmdTimeout)
		roOut, roErr := c.runner(roCtx, rt.cmsBin, []string{"diskreadonly", "-show"}, extraEnv, "")
		roCancel()
		if roErr == nil && strings.TrimSpace(roOut) != "" {
			if usage, thresh, prot, trig, ok := ParseCMSDiskReadOnlyOutput(roOut); ok {
				if usage > 0 {
					info.DiskUsagePct = usage
				}
				if thresh > 0 {
					info.DiskThresholdPct = thresh
				}
				info.DiskProtectEnabled = prot
				info.DiskReadOnlyTriggered = trig
			}
		}
	}

	// Fallback disk usage check on ogracData / cmsHome filesystem if cms diskreadonly didn't report usage
	if info.DiskUsagePct <= 0 {
		checkPath := rt.ogracData
		if checkPath == "" {
			checkPath = rt.cmsHome
		}
		if checkPath != "" {
			if du, err := disk.UsageWithContext(ctx, checkPath); err == nil && du != nil {
				info.DiskUsagePct = round2(du.UsedPercent)
			}
		}
	}
	return info
}

const openGaussBatchSQL = `
SELECT 'META' || '|' || current_setting('server_version') || '|' || CASE WHEN pg_is_in_recovery() THEN '1' ELSE '0' END || '|' || COALESCE(CAST(EXTRACT(EPOCH FROM (now() - pg_postmaster_start_time())) AS BIGINT), 0) || '|' || current_setting('max_connections');
SELECT 'SESS' || '|' || COUNT(*) || '|' || COALESCE(SUM(CASE WHEN state = 'active' THEN 1 ELSE 0 END), 0) || '|' || COALESCE(SUM(CASE WHEN state LIKE 'idle in transaction%' THEN 1 ELSE 0 END), 0) || '|' || COALESCE(SUM(CASE WHEN waiting THEN 1 ELSE 0 END), 0) || '|' || COALESCE(SUM(CASE WHEN state = 'active' AND query_start IS NOT NULL AND now() - query_start > interval '3 seconds' THEN 1 ELSE 0 END), 0) FROM pg_stat_activity;
SELECT 'STAT' || '|' || COALESCE(SUM(xact_commit), 0) || '|' || COALESCE(SUM(xact_rollback), 0) || '|' || COALESCE(SUM(blks_read), 0) || '|' || COALESCE(SUM(blks_hit), 0) || '|' || COALESCE(SUM(deadlocks), 0) || '|' || COALESCE(SUM(pg_database_size(datname)), 0) FROM pg_stat_database;
SELECT 'PARAM' || '|' || name || '|' || COALESCE(setting, '') || '|' || COALESCE(unit, '') || '|' || COALESCE(boot_val, '') || '|' || COALESCE(context, '') || '|' || CASE WHEN pending_restart THEN '1' ELSE '0' END FROM pg_settings;
`

func (c *DBCollector) collectOpenGaussSQL(
	ctx context.Context,
	rt discoveredRuntime,
	snap *store.DBSnapshot,
	paramMap map[string]store.DBParamItem,
) error {
	port := c.cfg.DBPort
	if port <= 0 {
		port = rt.detectedPort
	}
	if port <= 0 {
		port = 5432
	}
	snap.Payload.Port = port

	args := []string{"-d", c.cfg.DBName, "-p", strconv.Itoa(port), "-X", "-At", "-F", "|", "-c", openGaussBatchSQL}
	if c.cfg.DBHost != "" {
		args = append([]string{"-h", c.cfg.DBHost}, args...)
	}
	if c.cfg.DBUser != "" {
		args = append([]string{"-U", c.cfg.DBUser}, args...)
	}
	extraEnv := buildLibEnv(rt.gaussHome)
	if c.cfg.DBPassword != "" {
		extraEnv = append(extraEnv, "PGPASSWORD="+c.cfg.DBPassword)
	}

	cmdCtx, cancel := context.WithTimeout(ctx, c.cfg.CmdTimeout)
	defer cancel()
	out, err := c.runner(cmdCtx, rt.gsqlBin, args, extraEnv, "")
	if err != nil {
		return err
	}
	return ApplyOpenGaussBatchOutput(out, snap, paramMap)
}

const ogracBatchSQL = `SET HEADING OFF;
SET FEEDBACK OFF;
SET LINESIZE 32767;
SELECT 'OG_SESS|' || COUNT(*) || '|' || COALESCE(SUM(CASE WHEN STATUS = 'ACTIVE' THEN 1 ELSE 0 END), 0) || '|' || COALESCE(SUM(CASE WHEN WAIT_EVENT IS NOT NULL AND WAIT_EVENT <> '' AND STATUS = 'ACTIVE' THEN 1 ELSE 0 END), 0) FROM SYS.DV_SESSIONS;
SELECT 'OG_STAT|' || NAME || '|' || VALUE FROM SYS.DV_SYS_STATS WHERE LOWER(NAME) IN ('user commits', 'commits', 'user rollbacks', 'rollbacks', 'execute count', 'db block gets', 'consistent gets', 'physical reads');
SELECT 'OG_PARAM|' || NAME || '|' || COALESCE(VALUE, '') || '|' || COALESCE(RUNTIME_VALUE, '') || '|' || COALESCE(DEFAULT_VALUE, '') || '|' || COALESCE(EFFECTIVE, '') FROM SYS.DV_PARAMETERS;
EXIT;
`

func (c *DBCollector) collectOGRACSQL(
	ctx context.Context,
	rt discoveredRuntime,
	snap *store.DBSnapshot,
	paramMap map[string]store.DBParamItem,
	primaryMetrics bool,
) error {
	connParts := strings.Fields(c.cfg.OgracConn)
	args := append(connParts, "-q")
	extraEnv := buildLibEnv(rt.ogracHome, rt.cmsHome, rt.dssHome)
	if rt.ogracData != "" {
		extraEnv = append(extraEnv, "OGDB_DATA="+rt.ogracData, "CTDB_DATA="+rt.ogracData)
	}

	cmdCtx, cancel := context.WithTimeout(ctx, c.cfg.CmdTimeout)
	defer cancel()
	out, err := c.runner(cmdCtx, rt.ogsqlBin, args, extraEnv, ogracBatchSQL)
	if err != nil {
		return err
	}
	return ApplyOGRACBatchOutput(out, snap, paramMap, primaryMetrics)
}

// ParseKeyValueConfigFile parses KEY = VALUE lines from ogracd.ini, cms.ini, dss_inst.ini, or postgresql.conf.
func ParseKeyValueConfigFile(content string) map[string]string {
	out := make(map[string]string)
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if key == "" {
			continue
		}
		val = stripInlineCommentAndQuotes(val)
		out[key] = val
	}
	return out
}

func stripInlineCommentAndQuotes(v string) string {
	v = strings.TrimSpace(v)
	if len(v) == 0 {
		return ""
	}
	if v[0] == '\'' || v[0] == '"' {
		quote := v[0]
		end := strings.IndexByte(v[1:], quote)
		if end >= 0 {
			return v[1 : 1+end]
		}
		return strings.Trim(v, "'\"")
	}
	for i := 0; i < len(v); i++ {
		if (v[i] == '#' || v[i] == ';') && (i == 0 || v[i-1] == ' ' || v[i-1] == '\t') {
			v = strings.TrimSpace(v[:i])
			break
		}
	}
	return v
}

var datePrefixRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

// ParseCMSStatOutput parses `cms stat` CLI output into structured node/resource entries.
func ParseCMSStatOutput(out string) (resources []store.OGRACCMSResource, nodeCount int, onlineNodes int, reformerNodeID int) {
	reformerNodeID = -1
	nodeAllOnline := make(map[int]bool)

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(strings.ToUpper(line), "NODE_ID") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		nodeID, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		res := store.OGRACCMSResource{
			NodeID:     nodeID,
			Name:       fields[1],
			Stat:       strings.ToUpper(fields[2]),
			PreStat:    strings.ToUpper(fields[3]),
			TargetStat: strings.ToUpper(fields[4]),
			WorkStat:   normalizeCMSWorkStat(fields[5]),
		}
		if len(fields) >= 8 {
			if sid, err := strconv.Atoi(fields[6]); err == nil {
				res.SessionID = sid
			}
			if iid, err := strconv.Atoi(fields[7]); err == nil {
				res.InstanceID = iid
			}
		}
		// Column 8 is ROLE (e.g. REFORMER), which is blank on non-reformer rows (making fields[8] a YYYY-MM-DD timestamp).
		if len(fields) >= 9 && !datePrefixRe.MatchString(fields[8]) {
			if _, numErr := strconv.Atoi(fields[8]); numErr != nil {
				res.Role = strings.ToUpper(fields[8])
			}
		}
		if res.Role == "REFORMER" && strings.EqualFold(res.Name, "db") {
			reformerNodeID = nodeID
		} else if res.Role == "REFORMER" && reformerNodeID < 0 {
			reformerNodeID = nodeID
		}

		prev, seen := nodeAllOnline[nodeID]
		isOnline := res.Stat == "ONLINE"
		if !seen {
			nodeAllOnline[nodeID] = isOnline
		} else {
			nodeAllOnline[nodeID] = prev && isOnline
		}
		resources = append(resources, res)
	}

	nodeCount = len(nodeAllOnline)
	for _, allUp := range nodeAllOnline {
		if allUp {
			onlineNodes++
		}
	}
	return resources, nodeCount, onlineNodes, reformerNodeID
}

func normalizeCMSWorkStat(raw string) string {
	switch strings.TrimSpace(raw) {
	case "0":
		return "RC_JOINING"
	case "1":
		return "RC_JOINED"
	case "2":
		return "RC_LEAVING"
	case "3":
		return "RC_LEFT"
	default:
		return strings.ToUpper(strings.TrimSpace(raw))
	}
}

var pctNumberRe = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*%?`)

// ParseCMSDiskReadOnlyOutput parses `cms diskreadonly -show` output.
func ParseCMSDiskReadOnlyOutput(out string) (usagePct, thresholdPct float64, protectEnabled, roTriggered, ok bool) {
	protectEnabled = true
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.Contains(upper, "THRESHOLD"):
			if v, found := lastFloatInLine(line); found {
				thresholdPct = v
				ok = true
			}
		case strings.Contains(upper, "PROTECT") || strings.Contains(upper, "AUTO_CHANGE"):
			if strings.Contains(upper, "FALSE") || strings.Contains(upper, "DISABLE") || strings.HasSuffix(upper, " 0") {
				protectEnabled = false
			} else if strings.Contains(upper, "TRUE") || strings.Contains(upper, "ENABLE") || strings.HasSuffix(upper, " 1") {
				protectEnabled = true
			}
			ok = true
		case strings.Contains(upper, "READONLY") && (strings.Contains(upper, "STATE") || strings.Contains(upper, "STATUS") || strings.Contains(upper, "TRIGGER")):
			if strings.Contains(upper, "TRUE") || strings.Contains(upper, "READONLY") && !strings.Contains(upper, "FALSE") && !strings.Contains(upper, "NORMAL") && !strings.Contains(upper, "READWRITE") {
				if strings.HasSuffix(upper, "TRUE") || strings.HasSuffix(upper, "YES") || strings.HasSuffix(upper, "ON") || strings.HasSuffix(upper, " 1") {
					roTriggered = true
				}
			}
			ok = true
		case strings.Contains(upper, "USAGE") && !strings.Contains(upper, "INTERVAL") && !strings.Contains(upper, "THRESHOLD"):
			if v, found := lastFloatInLine(line); found {
				usagePct = v
				ok = true
			}
		}
	}
	return usagePct, thresholdPct, protectEnabled, roTriggered, ok
}

func lastFloatInLine(line string) (float64, bool) {
	matches := pctNumberRe.FindAllStringSubmatch(line, -1)
	if len(matches) == 0 {
		return 0, false
	}
	last := matches[len(matches)-1][1]
	v, err := strconv.ParseFloat(last, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ApplyOpenGaussBatchOutput parses batched `gsql` pipe-delimited rows into snap and paramMap.
func ApplyOpenGaussBatchOutput(out string, snap *store.DBSnapshot, paramMap map[string]store.DBParamItem) error {
	parsedAny := false
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		switch parts[0] {
		case "META":
			if len(parts) < 5 {
				continue
			}
			parsedAny = true
			snap.Version = strings.TrimSpace(parts[1])
			inRec := strings.TrimSpace(parts[2]) == "1"
			if inRec {
				snap.Role = "Standby"
				snap.ReadOnly = true
				snap.Point.ReadOnly = true
			} else if snap.Role == "" {
				snap.Role = "Primary"
			}
			if up, err := strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64); err == nil {
				snap.Payload.UptimeSec = up
			}
			if maxConn, err := strconv.Atoi(strings.TrimSpace(parts[4])); err == nil && maxConn > 0 {
				snap.Point.MaxConnections = maxConn
			}

		case "SESS":
			if len(parts) < 6 {
				continue
			}
			parsedAny = true
			snap.Point.SessionsTotal, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
			snap.Point.SessionsActive, _ = strconv.Atoi(strings.TrimSpace(parts[2]))
			snap.Point.SessionsIdleInTx, _ = strconv.Atoi(strings.TrimSpace(parts[3]))
			snap.Point.SessionsWaiting, _ = strconv.Atoi(strings.TrimSpace(parts[4]))
			snap.Point.SlowQueries, _ = strconv.Atoi(strings.TrimSpace(parts[5]))
			if snap.Point.MaxConnections > 0 {
				snap.Point.ConnUsagePct = round2((float64(snap.Point.SessionsTotal) / float64(snap.Point.MaxConnections)) * 100)
			}

		case "STAT":
			if len(parts) < 7 {
				continue
			}
			parsedAny = true
			commits, _ := strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
			rollbacks, _ := strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
			blksRead, _ := strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64)
			blksHit, _ := strconv.ParseUint(strings.TrimSpace(parts[4]), 10, 64)
			deadlocks, _ := strconv.ParseUint(strings.TrimSpace(parts[5]), 10, 64)
			dbSize, _ := strconv.ParseUint(strings.TrimSpace(parts[6]), 10, 64)

			snap.Payload.XactCommitTotal = commits
			snap.Payload.XactRollbackTotal = rollbacks
			snap.Payload.BlksReadTotal = blksRead
			snap.Payload.BlksHitTotal = blksHit
			snap.Payload.DeadlocksTotal = deadlocks
			snap.Point.DBSizeBytes = dbSize
			if blksHit+blksRead > 0 {
				snap.Point.CacheHitPct = round2((float64(blksHit) / float64(blksHit+blksRead)) * 100)
			} else {
				snap.Point.CacheHitPct = 100
			}

		case "PARAM":
			if len(parts) < 7 {
				continue
			}
			name := strings.TrimSpace(parts[1])
			if name == "" {
				continue
			}
			setting := strings.TrimSpace(parts[2])
			unit := strings.TrimSpace(parts[3])
			bootVal := strings.TrimSpace(parts[4])
			ctxType := strings.TrimSpace(parts[5])
			pendingRestart := strings.TrimSpace(parts[6]) == "1"

			displayRuntime := formatGUCValueWithUnit(setting, unit)
			key := "guc:" + strings.ToUpper(name)
			item := paramMap[key]
			item.Name = name
			item.Category = "guc"
			item.RuntimeValue = displayRuntime
			item.Unit = unit
			if item.DefaultValue == "" {
				item.DefaultValue = formatGUCValueWithUnit(bootVal, unit)
			}
			if ctxType == "postmaster" {
				item.Effective = "reboot"
			} else if ctxType != "" {
				item.Effective = "immediate"
			}
			if item.SourceFile == "" {
				item.SourceFile = "postgresql.conf"
			}
			item.HasRuntime = true
			if pendingRestart {
				item.Drift = true
				item.InSync = false
			}
			paramMap[key] = item
		}
	}
	if !parsedAny {
		return fmt.Errorf("unexpected empty gsql output")
	}
	return nil
}

func formatGUCValueWithUnit(setting, unit string) string {
	if unit == "" || setting == "" {
		return setting
	}
	// Convert PostgreSQL/openGauss block units like "8kB" * N into human MB/GB or kB so they match postgresql.conf
	if unit == "8kB" {
		if n, err := strconv.ParseInt(setting, 10, 64); err == nil && n > 0 {
			kb := n * 8
			if kb%(1024*1024) == 0 {
				return fmt.Sprintf("%dGB", kb/(1024*1024))
			}
			if kb%1024 == 0 {
				return fmt.Sprintf("%dMB", kb/1024)
			}
			return fmt.Sprintf("%dkB", kb)
		}
	}
	if unit == "kB" || unit == "MB" || unit == "GB" || unit == "ms" || unit == "s" || unit == "min" {
		if _, err := strconv.ParseInt(setting, 10, 64); err == nil {
			return setting + unit
		}
	}
	return setting
}

// ApplyOGRACBatchOutput parses `ogsql` / `ctsql` pipe-delimited output from DV_SESSIONS, DV_SYS_STATS, and DV_PARAMETERS.
func ApplyOGRACBatchOutput(out string, snap *store.DBSnapshot, paramMap map[string]store.DBParamItem, primaryMetrics bool) error {
	parsedAny := false
	var logicalReads, physReads uint64

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if idx := strings.Index(line, "OG_"); idx > 0 {
			line = line[idx:]
		}
		parts := strings.Split(line, "|")
		switch parts[0] {
		case "OG_SESS":
			if len(parts) < 4 {
				continue
			}
			parsedAny = true
			if primaryMetrics {
				snap.Point.SessionsTotal, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
				snap.Point.SessionsActive, _ = strconv.Atoi(strings.TrimSpace(parts[2]))
				snap.Point.SessionsWaiting, _ = strconv.Atoi(strings.TrimSpace(parts[3]))
			}

		case "OG_STAT":
			if len(parts) < 3 {
				continue
			}
			parsedAny = true
			statName := strings.ToLower(strings.TrimSpace(parts[1]))
			val, _ := strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
			switch statName {
			case "user commits", "commits":
				if primaryMetrics || snap.Payload.XactCommitTotal == 0 {
					snap.Payload.XactCommitTotal = val
				}
			case "user rollbacks", "rollbacks":
				if primaryMetrics || snap.Payload.XactRollbackTotal == 0 {
					snap.Payload.XactRollbackTotal = val
				}
			case "db block gets", "consistent gets":
				logicalReads += val
			case "physical reads":
				physReads += val
			}

		case "OG_PARAM":
			if len(parts) < 6 {
				continue
			}
			parsedAny = true
			name := strings.TrimSpace(parts[1])
			if name == "" {
				continue
			}
			cfgVal := strings.TrimSpace(parts[2])
			runVal := strings.TrimSpace(parts[3])
			defVal := strings.TrimSpace(parts[4])
			eff := strings.ToLower(strings.TrimSpace(parts[5]))
			if runVal == "" {
				runVal = cfgVal
			}

			if primaryMetrics && strings.EqualFold(name, "SESSIONS") {
				if maxS, err := strconv.Atoi(runVal); err == nil && maxS > 0 {
					snap.Point.MaxConnections = maxS
				}
			}

			key := "ogracd:" + strings.ToUpper(name)
			item := paramMap[key]
			item.Name = name
			item.Category = "ogracd"
			item.RuntimeValue = runVal
			item.DefaultValue = defVal
			item.Effective = eff
			item.HasRuntime = true
			if !item.HasFile && cfgVal != "" && cfgVal != runVal {
				item.FileValue = cfgVal
				item.HasFile = true
			}
			if item.SourceFile == "" {
				item.SourceFile = "ogracd.ini"
			}
			paramMap[key] = item
		}
	}

	if primaryMetrics {
		if snap.Point.MaxConnections > 0 && snap.Point.SessionsTotal > 0 {
			snap.Point.ConnUsagePct = round2((float64(snap.Point.SessionsTotal) / float64(snap.Point.MaxConnections)) * 100)
		}
		if logicalReads > 0 {
			if physReads >= logicalReads {
				snap.Point.CacheHitPct = 0
			} else {
				snap.Point.CacheHitPct = round2((float64(logicalReads-physReads) / float64(logicalReads)) * 100)
			}
		} else if parsedAny && snap.Point.CacheHitPct == 0 {
			snap.Point.CacheHitPct = 100
		}
	}
	if !parsedAny {
		return fmt.Errorf("no diagnostic rows returned from ogsql")
	}
	return nil
}

func (c *DBCollector) discover(ctx context.Context) discoveredRuntime {
	rt := discoveredRuntime{
		gaussHome:    os.Getenv("GAUSSHOME"),
		gaussData:    firstNonEmpty(os.Getenv("GAUSSDATA"), os.Getenv("PGDATA")),
		ogracHome:    firstNonEmpty(os.Getenv("OGDB_HOME"), os.Getenv("OGRAC_HOME"), os.Getenv("CTDB_HOME")),
		ogracData:    firstNonEmpty(os.Getenv("OGDB_DATA"), os.Getenv("OGRAC_DATA"), os.Getenv("CTDB_DATA")),
		cmsHome:      os.Getenv("CMS_HOME"),
		dssHome:      os.Getenv("DSS_HOME"),
		gsqlBin:      c.cfg.GsqlBin,
		ogsqlBin:     c.cfg.OgsqlBin,
		cmsBin:       c.cfg.CMSBin,
		ogracIniPath: c.cfg.OgracIniPath,
		cmsIniPath:   c.cfg.CMSIniPath,
		dssIniPath:   c.cfg.DSSIniPath,
		pgConfPath:   c.cfg.PGConfPath,
	}

	procs, err := process.ProcessesWithContext(ctx)
	if err == nil {
		for _, p := range procs {
			name, err := p.NameWithContext(ctx)
			if err != nil {
				continue
			}
			lower := strings.ToLower(strings.TrimSpace(name))
			switch lower {
			case "gaussdb":
				rt.hasGaussDB = true
				if exe, err := p.ExeWithContext(ctx); err == nil && exe != "" && rt.gaussHome == "" {
					rt.gaussHome = filepath.Dir(filepath.Dir(exe))
				}
				if args, err := p.CmdlineSliceWithContext(ctx); err == nil {
					if d := extractFlagValue(args, "-D"); d != "" && rt.gaussData == "" {
						rt.gaussData = d
					}
					if pStr := extractFlagValue(args, "-p"); pStr != "" && rt.detectedPort == 0 {
						rt.detectedPort, _ = strconv.Atoi(pStr)
					}
				}
			case "ogracd", "cantiand":
				rt.hasOgracd = true
				if exe, err := p.ExeWithContext(ctx); err == nil && exe != "" && rt.ogracHome == "" {
					rt.ogracHome = filepath.Dir(filepath.Dir(exe))
				}
				if args, err := p.CmdlineSliceWithContext(ctx); err == nil {
					if d := extractFlagValue(args, "-D"); d != "" && rt.ogracData == "" {
						rt.ogracData = d
					}
				}
			case "cms":
				rt.hasCMSProc = true
				if exe, err := p.ExeWithContext(ctx); err == nil && exe != "" && rt.cmsHome == "" {
					rt.cmsHome = filepath.Dir(filepath.Dir(exe))
				}
			case "dssserver":
				rt.hasDSSProc = true
				if exe, err := p.ExeWithContext(ctx); err == nil && exe != "" && rt.dssHome == "" {
					rt.dssHome = filepath.Dir(filepath.Dir(exe))
				}
				if args, err := p.CmdlineSliceWithContext(ctx); err == nil {
					if d := extractFlagValue(args, "-D"); d != "" && rt.dssHome == "" {
						rt.dssHome = d
					}
				}
			}
		}
	}

	// Resolve binaries
	if rt.gsqlBin == "" {
		rt.gsqlBin = findExecutable(
			joinIf(rt.gaussHome, "bin", "gsql"),
			"/usr/local/opengauss/bin/gsql",
			"gsql",
		)
	}
	if rt.ogsqlBin == "" {
		rt.ogsqlBin = findExecutable(
			joinIf(rt.ogracHome, "bin", "ogsql"),
			joinIf(rt.ogracHome, "bin", "ctsql"),
			"/opt/ograc/ograc_server/bin/ogsql",
			"/opt/ograc/ograc_server/bin/ctsql",
			"/opt/cantian/cantian_server/bin/ctsql",
			"ogsql",
			"ctsql",
		)
	}
	if rt.cmsBin == "" {
		rt.cmsBin = findExecutable(
			joinIf(rt.cmsHome, "bin", "cms"),
			joinIf(rt.ogracHome, "bin", "cms"),
			"/opt/ograc/cms/bin/cms",
			"/opt/cantian/cms/bin/cms",
			"cms",
		)
	}

	// Resolve config files
	if rt.ogracIniPath == "" {
		rt.ogracIniPath = findReadableFile(
			joinIf(rt.ogracData, "cfg", "ogracd.ini"),
			joinIf(rt.ogracData, "cfg", "cantiand.ini"),
			joinIf(rt.ogracHome, "cfg", "ogracd.ini"),
			"/mnt/dbdata/local/ograc/tmp/data/cfg/ogracd.ini",
			"/mnt/dbdata/local/cantian/tmp/data/cfg/cantiand.ini",
			"/opt/ograc/data/cfg/ogracd.ini",
		)
	}
	if rt.cmsIniPath == "" {
		rt.cmsIniPath = findReadableFile(
			joinIf(rt.cmsHome, "cfg", "cms.ini"),
			"/opt/ograc/cms/cfg/cms.ini",
			"/mnt/dbdata/local/cms/cfg/cms.ini",
		)
	}
	if rt.dssIniPath == "" {
		rt.dssIniPath = findReadableFile(
			joinIf(rt.dssHome, "cfg", "dss_inst.ini"),
			"/opt/ograc/dss/cfg/dss_inst.ini",
		)
	}
	if rt.pgConfPath == "" && rt.gaussData != "" {
		rt.pgConfPath = findReadableFile(filepath.Join(rt.gaussData, "postgresql.conf"))
	}
	if rt.detectedPort == 0 && rt.pgConfPath != "" {
		if b, err := os.ReadFile(rt.pgConfPath); err == nil {
			kvs := ParseKeyValueConfigFile(string(b))
			if pStr, ok := kvs["port"]; ok {
				rt.detectedPort, _ = strconv.Atoi(pStr)
			}
		}
	}
	return rt
}

func extractFlagValue(args []string, flagName string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == flagName && i+1 < len(args) {
			return strings.TrimSpace(args[i+1])
		}
		if strings.HasPrefix(args[i], flagName+"=") {
			return strings.TrimSpace(strings.TrimPrefix(args[i], flagName+"="))
		}
	}
	return ""
}

func joinIf(base string, elems ...string) string {
	if strings.TrimSpace(base) == "" {
		return ""
	}
	parts := append([]string{base}, elems...)
	return filepath.Join(parts...)
}

func findExecutable(candidates ...string) string {
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if filepath.IsAbs(cand) {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
			continue
		}
		if p, err := exec.LookPath(cand); err == nil && p != "" {
			return p
		}
	}
	return ""
}

func findReadableFile(candidates ...string) string {
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func buildLibEnv(homes ...string) []string {
	var libDirs []string
	seen := make(map[string]struct{})
	for _, h := range homes {
		if strings.TrimSpace(h) == "" {
			continue
		}
		for _, sub := range []string{"lib", "add-ons"} {
			d := filepath.Join(h, sub)
			if _, ok := seen[d]; ok {
				continue
			}
			if info, err := os.Stat(d); err == nil && info.IsDir() {
				seen[d] = struct{}{}
				libDirs = append(libDirs, d)
			}
		}
	}
	if len(libDirs) == 0 {
		return nil
	}
	cur := os.Getenv("LD_LIBRARY_PATH")
	if cur != "" {
		libDirs = append(libDirs, cur)
	}
	return []string{"LD_LIBRARY_PATH=" + strings.Join(libDirs, string(os.PathListSeparator))}
}

var importantGUCParams = map[string]struct{}{
	"MAX_CONNECTIONS":              {},
	"SHARED_BUFFERS":               {},
	"WORK_MEM":                     {},
	"MAINTENANCE_WORK_MEM":         {},
	"EFFECTIVE_CACHE_SIZE":         {},
	"MAX_PROCESS_MEMORY":           {},
	"ENABLE_THREAD_POOL":           {},
	"THREAD_POOL_ATTR":             {},
	"WAL_LEVEL":                    {},
	"SYNCHRONOUS_COMMIT":           {},
	"CHECKPOINT_SEGMENTS":          {},
	"MAX_WAL_SIZE":                 {},
	"CHECKPOINT_COMPLETION_TARGET": {},
	"LOG_MIN_DURATION_STATEMENT":   {},
	"PASSWORD_ENCRYPTION_TYPE":     {},
	"LISTEN_ADDRESSES":             {},
	"PORT":                         {},
	"SS_ENABLE_DSS":                {},
	"SS_ENABLE_DMS":                {},
	"SS_INTERCONNECT_URL":          {},
}

func filterTopParams(sorted []store.DBParamItem, maxItems int) []store.DBParamItem {
	out := make([]store.DBParamItem, 0, maxItems)
	var rest []store.DBParamItem
	for _, p := range sorted {
		if len(out) >= maxItems {
			break
		}
		_, isKeyGUC := importantGUCParams[strings.ToUpper(p.Name)]
		// Always prioritize drifted parameters, all oGRAC/CMS/DSS parameters, and explicitly configured file parameters!
		if p.Drift || p.Category != "guc" || p.HasFile || isKeyGUC {
			out = append(out, p)
		} else {
			rest = append(rest, p)
		}
	}
	for _, p := range rest {
		if len(out) >= maxItems {
			break
		}
		out = append(out, p)
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}
