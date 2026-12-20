package report

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"time"
)

// RenderCSV emits a UTF-8 BOM CSV file (Excel-safe for CJK) in either "summary" (per-node) or "daily" (date x node) mode.
func RenderCSV(d *ReportData, mode string) ([]byte, error) {
	zh := IsZh(d.Lang)
	var buf bytes.Buffer
	// UTF-8 BOM so Microsoft Excel opens Chinese headers and node names without mojibake
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(&buf)

	fmtTS := func(ts int64) string {
		if ts <= 0 {
			return ""
		}
		return time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04:05")
	}

	if mode == "daily" {
		if zh {
			_ = w.Write([]string{
				"日期", "节点ID", "节点名称", "角色",
				"下行流量(Bytes)", "上行流量(Bytes)", "总流量(Bytes)",
				"下行(易读)", "上行(易读)", "总计(易读)", "有效采样时长(秒)",
			})
		} else {
			_ = w.Write([]string{
				"Date", "Host ID", "Node Name", "Role",
				"Rx Bytes", "Tx Bytes", "Total Bytes",
				"Rx Human", "Tx Human", "Total Human", "Covered Seconds",
			})
		}
		for _, row := range d.DailyNodeRows {
			_ = w.Write([]string{
				row.Date,
				row.HostID,
				row.NodeName,
				RoleLabel(row.Role, zh),
				strconv.FormatUint(row.RxBytes, 10),
				strconv.FormatUint(row.TxBytes, 10),
				strconv.FormatUint(row.TotalBytes, 10),
				FormatBytes(row.RxBytes),
				FormatBytes(row.TxBytes),
				FormatBytes(row.TotalBytes),
				strconv.FormatInt(row.CoveredSec, 10),
			})
		}
	} else {
		if zh {
			_ = w.Write([]string{
				"节点ID", "节点名称", "角色", "IP", "当前状态",
				"数据覆盖率(%)", "在线率SLA(%)", "有效采样时长(秒)",
				"累计下行(Bytes)", "累计上行(Bytes)", "累计总流量(Bytes)",
				"累计下行", "累计上行", "累计总流量",
				"下行占比(%)", "上行占比(%)",
				"平均带宽(B/s)", "P95带宽(B/s)", "峰值带宽(B/s)", "峰值时间",
				"CPU均值(%)", "CPU_P95(%)", "CPU峰值(%)",
				"内存均值(%)", "内存P95(%)", "内存峰值(%)", "最低可用内存(Bytes)",
				"磁盘当前(%)", "磁盘变化(%)", "Load1均值", "Load1峰值",
				"首个样本时间", "末个样本时间",
			})
		} else {
			_ = w.Write([]string{
				"Host ID", "Node Name", "Role", "Primary IP", "Status",
				"Data Coverage (%)", "Online SLA (%)", "Covered Seconds",
				"Rx Bytes", "Tx Bytes", "Total Bytes",
				"Rx Human", "Tx Human", "Total Human",
				"Rx Share (%)", "Tx Share (%)",
				"Avg BW (B/s)", "P95 BW (B/s)", "Peak BW (B/s)", "Peak Timestamp",
				"CPU Avg (%)", "CPU P95 (%)", "CPU Max (%)",
				"Mem Avg (%)", "Mem P95 (%)", "Mem Max (%)", "Min MemAvail (Bytes)",
				"Disk End (%)", "Disk Delta (%)", "Load1 Avg", "Load1 Max",
				"First Sample", "Last Sample",
			})
		}
		for _, n := range d.Nodes {
			_ = w.Write([]string{
				n.HostID,
				n.Name,
				RoleLabel(n.Role, zh),
				n.PrimaryIP,
				n.StatusNow,
				fmt.Sprintf("%.1f", n.DataCoveragePct),
				fmt.Sprintf("%.2f", n.OnlineSLAPct),
				strconv.FormatInt(n.CoveredSec, 10),
				strconv.FormatUint(n.RxBytes, 10),
				strconv.FormatUint(n.TxBytes, 10),
				strconv.FormatUint(n.TotalBytes, 10),
				FormatBytes(n.RxBytes),
				FormatBytes(n.TxBytes),
				FormatBytes(n.TotalBytes),
				fmt.Sprintf("%.1f", n.RxSharePct),
				fmt.Sprintf("%.1f", n.TxSharePct),
				fmt.Sprintf("%.0f", n.AvgTotalBPS),
				fmt.Sprintf("%.0f", n.P95TotalBPS),
				fmt.Sprintf("%.0f", n.PeakTotalBPS),
				fmtTS(n.PeakTotalTS),
				fmt.Sprintf("%.1f", n.CPUAvg),
				fmt.Sprintf("%.1f", n.CPUP95),
				fmt.Sprintf("%.1f", n.CPUMax),
				fmt.Sprintf("%.1f", n.MemAvg),
				fmt.Sprintf("%.1f", n.MemP95),
				fmt.Sprintf("%.1f", n.MemMax),
				strconv.FormatUint(n.MinMemAvailBytes, 10),
				fmt.Sprintf("%.1f", n.DiskEndPct),
				fmt.Sprintf("%.1f", n.DiskDeltaPct),
				fmt.Sprintf("%.2f", n.Load1Avg),
				fmt.Sprintf("%.2f", n.Load1Max),
				fmtTS(n.FirstSampleTS),
				fmtTS(n.LastSampleTS),
			})
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
