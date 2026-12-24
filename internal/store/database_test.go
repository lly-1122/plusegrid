package store

import (
	"context"
	"testing"
	"time"
)

func TestNormalizeParamComparableValue(t *testing.T) {
	cases := []struct {
		a, b string
		same bool
	}{
		{"1G", "1024M", true},
		{"1GB", "1073741824", true},
		{"128MB", "131072kB", true},
		{"TRUE", "on", true},
		{"'FALSE'", "off", true},
		{"85", "85.0", true},
		{"256M", "512M", false},
		{"TRUE", "FALSE", false},
	}
	for _, tc := range cases {
		na := NormalizeParamComparableValue(tc.a)
		nb := NormalizeParamComparableValue(tc.b)
		if (na == nb) != tc.same {
			t.Fatalf("NormalizeParamComparableValue(%q)=%q vs (%q)=%q, want same=%v", tc.a, na, tc.b, nb, tc.same)
		}
	}
}

func TestDBSnapshotDriftAndParamChangeTracking(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	h, err := st.CreateHost(ctx, Host{
		ID:        "h-ograc-1",
		Name:      "cloud-ograc-114",
		TokenHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Config: HostConfig{
			SourceType: "agent_pull",
			PullURL:    "http://192.0.2.10:9109",
			ProxyURL:   "socks5://user:secret@proxy.example:51080",
			DBEnabled:  true,
		},
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}

	// Verify API sanitization redacts proxy credentials
	san := h.SanitizedForAPI()
	if san.Config.ProxyURL != "" {
		t.Fatalf("expected SanitizedForAPI to clear ProxyURL, got %q", san.Config.ProxyURL)
	}
	if san.Config.ProxyDisplay != "socks5://***@proxy.example:51080" || !san.Config.HasProxy || !san.Config.HasProxyAuth {
		t.Fatalf("unexpected masked proxy display: %+v", san.Config)
	}

	baseTS := int64(1798000000)
	snap1 := DBSnapshot{
		HostID:  h.ID,
		TS:      baseTS,
		Status:  DBStatusUp,
		Engine:  "openGauss + oGRAC",
		Version: "7.0.0-RC3",
		Role:    "Reformer",
		Point: DBMetricPoint{
			TS:             baseTS,
			Up:             true,
			PingMS:         2.4,
			SessionsTotal:  42,
			SessionsActive: 6,
			MaxConnections: 200,
			TPSCommit:      318.5,
			CacheHitPct:    99.2,
		},
		Payload: DBSnapshotPayload{
			Port: 1611,
			OGRAC: &OGRACClusterInfo{
				Detected:       true,
				CMSOnline:      true,
				DSSOnline:      true,
				OGRACDOnline:   true,
				NodeCount:      2,
				OnlineNodes:    2,
				ReformerNodeID: 0,
				Resources: []OGRACCMSResource{
					{NodeID: 0, Name: "db", Stat: "ONLINE", WorkStat: "RC_JOINED", Role: "REFORMER"},
					{NodeID: 0, Name: "dss", Stat: "ONLINE", WorkStat: "RC_JOINED", Role: "REFORMER"},
				},
			},
			Params: []DBParamItem{
				{
					Name:         "DATA_BUFFER_SIZE",
					Category:     "ogracd",
					RuntimeValue: "1073741824",
					FileValue:    "1G",
					SourceFile:   "ogracd.ini",
					HasRuntime:   true,
					HasFile:      true,
				},
				{
					Name:         "SESSIONS",
					Category:     "ogracd",
					RuntimeValue: "200",
					FileValue:    "300", // pending restart drift!
					SourceFile:   "ogracd.ini",
					Effective:    "reboot",
					HasRuntime:   true,
					HasFile:      true,
				},
			},
		},
	}

	changes1, err := st.SaveDBSnapshot(ctx, snap1)
	if err != nil {
		t.Fatalf("SaveDBSnapshot 1: %v", err)
	}
	if len(changes1) != 0 {
		t.Fatalf("expected 0 changes on initial discovery snapshot, got %d", len(changes1))
	}

	got1, err := st.GetDBSnapshot(ctx, h.ID)
	if err != nil {
		t.Fatalf("GetDBSnapshot: %v", err)
	}
	if got1.ParamTotal != 2 || got1.ParamDriftCount != 1 {
		t.Fatalf("expected ParamTotal=2 ParamDriftCount=1, got %d / %d", got1.ParamTotal, got1.ParamDriftCount)
	}
	if !got1.HasOGRAC || !got1.CMSHealthy {
		t.Fatalf("expected healthy oGRAC flags, got has=%v cms=%v", got1.HasOGRAC, got1.CMSHealthy)
	}

	// Second snapshot: SESSIONS runtime catches up to 300 after restart, and a new file edit changes DATA_BUFFER_SIZE -> 2G
	snap2 := snap1
	snap2.TS = baseTS + 15
	snap2.Point.TS = baseTS + 15
	snap2.Point.TPSCommit = 412.0
	snap2.Payload.Params = []DBParamItem{
		{
			Name:         "DATA_BUFFER_SIZE",
			Category:     "ogracd",
			RuntimeValue: "1073741824",
			FileValue:    "2G",
			SourceFile:   "ogracd.ini",
			HasRuntime:   true,
			HasFile:      true,
		},
		{
			Name:         "SESSIONS",
			Category:     "ogracd",
			RuntimeValue: "300",
			FileValue:    "300",
			SourceFile:   "ogracd.ini",
			HasRuntime:   true,
			HasFile:      true,
		},
	}
	changes2, err := st.SaveDBSnapshot(ctx, snap2)
	if err != nil {
		t.Fatalf("SaveDBSnapshot 2: %v", err)
	}
	if len(changes2) != 2 {
		t.Fatalf("expected 2 recorded parameter changes (1 file, 1 runtime), got %d: %+v", len(changes2), changes2)
	}

	logged, err := st.ListDBParamChanges(ctx, h.ID, 20)
	if err != nil || len(logged) != 2 {
		t.Fatalf("ListDBParamChanges expected 2, got %d (err=%v)", len(logged), err)
	}

	pts, err := st.QueryDBMetricsSeries(ctx, h.ID, baseTS-10, baseTS+30)
	if err != nil || len(pts) != 2 {
		t.Fatalf("QueryDBMetricsSeries expected 2 points, got %d (err=%v)", len(pts), err)
	}

	if err := st.EnsureDefaultDBAlertRules(ctx); err != nil {
		t.Fatalf("EnsureDefaultDBAlertRules: %v", err)
	}
	ov, err := st.GetHostOverview(ctx, h.ID, time.Unix(baseTS+20, 0), 90*time.Second)
	if err != nil {
		t.Fatalf("GetHostOverview: %v", err)
	}
	if ov.Database == nil || ov.Database.Engine != "openGauss + oGRAC" {
		t.Fatalf("expected HostOverview.Database summary populated, got %+v", ov.Database)
	}
}
