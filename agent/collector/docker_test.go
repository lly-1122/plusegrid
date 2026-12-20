package collector

import (
	"math"
	"testing"
)

func TestDockerStatsMath(t *testing.T) {
	var st dockerStatsResponse
	st.CPUStats.CPUUsage.TotalUsage = 200_000_000
	st.PreCPUStats.CPUUsage.TotalUsage = 100_000_000
	st.CPUStats.SystemCPUUsage = 1_000_000_000
	st.PreCPUStats.SystemCPUUsage = 0
	st.CPUStats.OnlineCPUs = 4

	cpuPct := calcDockerCPUPercent(st)
	// (1e8 / 1e9) * 4 * 100 = 40.0%
	if math.Abs(cpuPct-40.0) > 0.01 {
		t.Fatalf("expected 40.0%% cpu, got %.2f", cpuPct)
	}

	st.MemoryStats.Usage = 300 * 1024 * 1024
	st.MemoryStats.Limit = 1024 * 1024 * 1024
	st.MemoryStats.Stats = map[string]uint64{"inactive_file": 44 * 1024 * 1024}

	used, limit, memPct := calcDockerMemory(st)
	if used != 256*1024*1024 || limit != 1024*1024*1024 || math.Abs(memPct-25.0) > 0.01 {
		t.Fatalf("unexpected docker mem: used=%d limit=%d pct=%.2f", used, limit, memPct)
	}
}

func TestLinuxPartitionAndNetFilters(t *testing.T) {
	if !isLinuxPartitionName("sda1") || isLinuxPartitionName("sda") {
		t.Fatalf("unexpected sda partition check")
	}
	if !isLinuxPartitionName("nvme0n1p2") || isLinuxPartitionName("nvme0n1") {
		t.Fatalf("unexpected nvme partition check")
	}
	if !isVirtualNetIface("veth12ab") || !isVirtualNetIface("docker0") || isVirtualNetIface("eth0") || isVirtualNetIface("enp3s0") {
		t.Fatalf("unexpected virtual net filter")
	}
}
