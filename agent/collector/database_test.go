package collector

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pulsegrid/pulsegrid/internal/store"
)

func TestParseKeyValueConfigFile(t *testing.T) {
	raw := `
# oGRAC core config
SESSIONS = 300 # inline comment
DATA_BUFFER_SIZE = 2G
ENABLE_DUAL_CLUSTER = TRUE ; semicolon comment
shared_buffers = '1GB'
`
	m := ParseKeyValueConfigFile(raw)
	if m["SESSIONS"] != "300" || m["DATA_BUFFER_SIZE"] != "2G" || m["ENABLE_DUAL_CLUSTER"] != "TRUE" || m["shared_buffers"] != "1GB" {
		t.Fatalf("unexpected parsed map: %+v", m)
	}
}

func TestParseCMSStatOutputHandlesBlankRoleBeforeTimestamps(t *testing.T) {
	cmsOut := `
NODE_ID  NAME     STAT     PRE_STAT  TARGET_STAT  WORK_STAT  SESSION_ID  INSTANCE_ID  ROLE       LAST_CHECK           HB_TIME
0        db       ONLINE   ONLINE    ONLINE       1          12          0            REFORMER   2026-12-23 15:00:01  2026-12-23 15:00:02
0        dss      ONLINE   ONLINE    ONLINE       1          11          0            REFORMER   2026-12-23 15:00:01  2026-12-23 15:00:02
1        db       ONLINE   ONLINE    ONLINE       1          15          1                       2026-12-23 15:00:01  2026-12-23 15:00:02
1        dss      OFFLINE  ONLINE    ONLINE       1          -1          1                       2026-12-23 15:00:01  2026-12-23 15:00:02
`
	res, nodeCount, onlineNodes, reformerID := ParseCMSStatOutput(cmsOut)
	if len(res) != 4 {
		t.Fatalf("expected 4 resources, got %d", len(res))
	}
	if nodeCount != 2 || onlineNodes != 1 || reformerID != 0 {
		t.Fatalf("expected nodes=2 online=1 reformer=0, got %d / %d / %d", nodeCount, onlineNodes, reformerID)
	}
	if res[0].Role != "REFORMER" || res[0].WorkStat != "RC_JOINED" {
		t.Fatalf("unexpected node 0 row: %+v", res[0])
	}
	if res[2].Role != "" {
		t.Fatalf("expected blank ROLE on non-reformer row (must not swallow date timestamp), got %q", res[2].Role)
	}
}

func TestDBCollectorOGRACEndToEndMock(t *testing.T) {
	dir := t.TempDir()
	ogracIni := filepath.Join(dir, "ogracd.ini")
	cmsIni := filepath.Join(dir, "cms.ini")
	fakeCMS := filepath.Join(dir, "cms")
	fakeOgsql := filepath.Join(dir, "ogsql")

	_ = os.WriteFile(ogracIni, []byte("SESSIONS = 400\nDATA_BUFFER_SIZE = 2G\nNEW_OGRAC_PARAM = 64\n"), 0o600)
	_ = os.WriteFile(cmsIni, []byte("_DISK_USAGE_THRESHOLD = 85\n_DISK_USAGE_PROTECT_ENABLE = TRUE\n"), 0o600)
	_ = os.WriteFile(fakeCMS, []byte("#!/bin/sh\n"), 0o700)
	_ = os.WriteFile(fakeOgsql, []byte("#!/bin/sh\n"), 0o700)

	col := NewDBCollector(DBCollectorConfig{
		Mode:         "ograc",
		CMSBin:       fakeCMS,
		OgsqlBin:     fakeOgsql,
		OgracIniPath: ogracIni,
		CMSIniPath:   cmsIni,
	})
	col.runner = func(_ context.Context, bin string, args []string, _ []string, _ string) (string, error) {
		if bin == fakeCMS && len(args) > 0 && args[0] == "stat" {
			return `
NODE_ID  NAME  STAT    PRE_STAT  TARGET_STAT  WORK_STAT  SESSION_ID  INSTANCE_ID  ROLE      LAST_CHECK
0        db    ONLINE  ONLINE    ONLINE       1          10          0            REFORMER  2026-12-23 15:10:00
0        dss   ONLINE  ONLINE    ONLINE       1          11          0            REFORMER  2026-12-23 15:10:00
`, nil
		}
		if bin == fakeCMS && len(args) > 0 && args[0] == "diskreadonly" {
			return "_DISK_USAGE_THRESHOLD = 85\nDISK_USAGE = 41.5%\nREADONLY_STATE = FALSE\n", nil
		}
		if bin == fakeOgsql {
			return strings.Join([]string{
				"OG_SESS|36|5|1",
				"OG_STAT|user commits|12000",
				"OG_STAT|user rollbacks|15",
				"OG_STAT|db block gets|90000",
				"OG_STAT|consistent gets|10000",
				"OG_STAT|physical reads|500",
				"OG_PARAM|SESSIONS|400|200|200|reboot",
				"OG_PARAM|DATA_BUFFER_SIZE|2G|2147483648|1G|reboot",
				"OG_PARAM|NEW_OGRAC_PARAM|64|64|32|immediate",
			}, "\n"), nil
		}
		return "", nil
	}

	snap := col.Collect(context.Background())
	if snap == nil {
		t.Fatalf("expected non-nil DBSnapshot")
	}
	if snap.Engine != "oGRAC" || snap.Status != store.DBStatusUp {
		t.Fatalf("expected oGRAC up, got engine=%q status=%q err=%q", snap.Engine, snap.Status, snap.ScrapeError)
	}
	if snap.Point.SessionsTotal != 36 || snap.Point.MaxConnections != 200 || snap.Point.ConnUsagePct != 18 {
		t.Fatalf("unexpected session metrics: %+v", snap.Point)
	}
	if snap.Point.CacheHitPct != 99.5 {
		t.Fatalf("expected 99.5%% cache hit, got %v", snap.Point.CacheHitPct)
	}
	// SESSIONS (file=400 vs runtime=200) must be flagged as Drift, while DATA_BUFFER_SIZE (2G vs 2147483648) must be InSync!
	if snap.ParamDriftCount != 1 {
		t.Fatalf("expected 1 drifted parameter (SESSIONS), got %d: %+v", snap.ParamDriftCount, snap.Payload.Params)
	}
	if snap.Payload.Params[0].Name != "SESSIONS" || !snap.Payload.Params[0].Drift {
		t.Fatalf("expected drifted SESSIONS sorted first, got %+v", snap.Payload.Params[0])
	}
}
