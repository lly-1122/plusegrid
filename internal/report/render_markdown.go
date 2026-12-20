package report

import (
	"fmt"
	"strings"
	"time"
)

// RenderMarkdown produces a structured, archive- and AI-friendly Markdown report.
func RenderMarkdown(d *ReportData) string {
	zh := IsZh(d.Lang)
	var b strings.Builder

	fmtTS := func(ts int64) string {
		if ts <= 0 {
			return "—"
		}
		return time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04")
	}

	if zh {
		fmt.Fprintf(&b, "# PulseGrid 运维与流量分析报告\n\n")
		fmt.Fprintf(&b, "- **统计区间**：%s ~ %s（%s，共 %s）\n", fmtTS(d.FromTS), fmtTS(d.ToTS), d.Timezone, FormatDuration(d.WindowSec, true))
		fmt.Fprintf(&b, "- **生成时间**：%s · **版本**：%s\n", fmtTS(d.GeneratedAt), d.Version)
		fmt.Fprintf(&b, "- **资产范围**：%s（主机 %d 台 / 网络设备 %d 台，当前在线 %d/%d）\n\n",
			scopeLabel(d.Scope, true), d.Summary.HostNodes, d.Summary.NetworkNodes, d.Summary.OnlineNodesNow, d.Summary.TotalNodes)
	} else {
		fmt.Fprintf(&b, "# PulseGrid Operations & Traffic Audit Report\n\n")
		fmt.Fprintf(&b, "- **Period**: %s to %s (%s, %s)\n", fmtTS(d.FromTS), fmtTS(d.ToTS), d.Timezone, FormatDuration(d.WindowSec, false))
		fmt.Fprintf(&b, "- **Generated**: %s · **Version**: %s\n", fmtTS(d.GeneratedAt), d.Version)
		fmt.Fprintf(&b, "- **Scope**: %s (%d Hosts / %d Network Devices, %d/%d online now)\n\n",
			scopeLabel(d.Scope, false), d.Summary.HostNodes, d.Summary.NetworkNodes, d.Summary.OnlineNodesNow, d.Summary.TotalNodes)
	}

	// 1. Executive Summary
	trafficLabelZh := "所选节点接口合计"
	trafficLabelEn := "Selected Interfaces Sum"
	trafficNoteZh := "按所选节点接口流量汇总"
	trafficNoteEn := "Sum across selected node interfaces"
	if d.Summary.TrafficBasis == "gateway" {
		trafficLabelZh = "出口总流量（主路由基准）"
		trafficLabelEn = "Gateway Egress Total"
		trafficNoteZh = "以主路由出口为基准，避免叠加下游 AP/主机重复统计"
		trafficNoteEn = "Gateway egress basis (prevents downstream AP/host double-counting)"
	}
	if zh {
		b.WriteString("## 1. 执行摘要 (Executive Summary)\n\n")
		b.WriteString("| 指标 | 数值 | 说明 |\n|---|---|---|\n")
		fmt.Fprintf(&b, "| 纳管节点 | %d 台 | 主机 %d · 网络设备 %d（当前在线 %d） |\n",
			d.Summary.TotalNodes, d.Summary.HostNodes, d.Summary.NetworkNodes, d.Summary.OnlineNodesNow)
		fmt.Fprintf(&b, "| 整体在线率 (SLA) | %.2f%% | 按节点实际纳管周期内有效采样占比计算 |\n", d.Summary.OverallSLAPct)
		fmt.Fprintf(&b, "| 平均数据覆盖率 | %.1f%% | 相对完整统计区间（离线/新接入时段不做外推） |\n", d.Summary.AvgDataCoveragePct)
		fmt.Fprintf(&b, "| %s | %s | 下行 %s · 上行 %s（%s） |\n",
			trafficLabelZh, FormatBytes(d.Summary.TotalTrafficBytes), FormatBytes(d.Summary.TotalRxBytes), FormatBytes(d.Summary.TotalTxBytes), trafficNoteZh)
		fmt.Fprintf(&b, "| 周期告警统计 | %d 条 | 严重 %d · 警告 %d · 平均恢复时长 MTTR %s |\n\n",
			d.Summary.IncidentsTotal, d.Summary.IncidentsCritical, d.Summary.IncidentsWarning, FormatDuration(d.Summary.AvgMTTRSec, true))
		if d.Summary.HasPartialCoverage {
			b.WriteString("> **数据覆盖说明**：部分节点在统计区间内为新接入或中途离线，表中已如实标注各节点的「覆盖率」与「实际样本区间」，流量仅对有效采样时段积分，未对离线空白期外推。\n\n")
		}
	} else {
		b.WriteString("## 1. Executive Summary\n\n")
		b.WriteString("| Metric | Value | Notes |\n|---|---|---|\n")
		fmt.Fprintf(&b, "| Managed Nodes | %d | %d Hosts · %d Network (%d online now) |\n",
			d.Summary.TotalNodes, d.Summary.HostNodes, d.Summary.NetworkNodes, d.Summary.OnlineNodesNow)
		fmt.Fprintf(&b, "| Overall Availability (SLA) | %.2f%% | Active monitoring span coverage |\n", d.Summary.OverallSLAPct)
		fmt.Fprintf(&b, "| Avg Data Coverage | %.1f%% | Relative to full window (no offline extrapolation) |\n", d.Summary.AvgDataCoveragePct)
		fmt.Fprintf(&b, "| %s | %s | Down %s · Up %s (%s) |\n",
			trafficLabelEn, FormatBytes(d.Summary.TotalTrafficBytes), FormatBytes(d.Summary.TotalRxBytes), FormatBytes(d.Summary.TotalTxBytes), trafficNoteEn)
		fmt.Fprintf(&b, "| Incidents & MTTR | %d | Critical %d · Warning %d · Avg MTTR %s |\n\n",
			d.Summary.IncidentsTotal, d.Summary.IncidentsCritical, d.Summary.IncidentsWarning, FormatDuration(d.Summary.AvgMTTRSec, false))
		if d.Summary.HasPartialCoverage {
			b.WriteString("> **Data Coverage Notice**: Some nodes were newly onboarded or offline during parts of the window. Coverage percentages and observed sample spans are explicitly listed below; traffic is integrated strictly over observed intervals.\n\n")
		}
	}

	// 2. Traffic & Bandwidth Audit
	if zh {
		b.WriteString("## 2. 流量与带宽审计\n\n")
		b.WriteString("| 节点 | 角色 | 覆盖率 / 在线率 | 累计下行 | 累计上行 | 累计总流量 | 上下行比 | 平均带宽 | P95 带宽 | 峰值带宽 (发生时间) |\n")
		b.WriteString("|---|---|---|---:|---:|---:|---|---:|---:|---|\n")
	} else {
		b.WriteString("## 2. Traffic & Bandwidth Audit\n\n")
		b.WriteString("| Node | Role | Coverage / SLA | Down (Rx) | Up (Tx) | Total Traffic | Down/Up | Avg BW | P95 BW | Peak BW (Timestamp) |\n")
		b.WriteString("|---|---|---|---:|---:|---:|---|---:|---:|---|\n")
	}
	if len(d.Nodes) == 0 {
		if zh {
			b.WriteString("| *暂无节点数据* | | | | | | | | | |\n")
		} else {
			b.WriteString("| *No nodes in scope* | | | | | | | | | |\n")
		}
	} else {
		for _, n := range d.Nodes {
			peakStr := "—"
			if n.PeakTotalBPS > 0 {
				peakStr = fmt.Sprintf("%s (%s)", FormatBPS(n.PeakTotalBPS), fmtTS(n.PeakTotalTS))
			}
			ratioStr := "—"
			if n.TotalBytes > 0 {
				ratioStr = fmt.Sprintf("%.0f%% / %.0f%%", n.RxSharePct, n.TxSharePct)
			}
			fmt.Fprintf(&b, "| %s | %s | %.1f%% / %.1f%% | %s | %s | %s | %s | %s | %s | %s |\n",
				mdEsc(n.Name), RoleLabel(n.Role, zh), n.DataCoveragePct, n.OnlineSLAPct,
				FormatBytes(n.RxBytes), FormatBytes(n.TxBytes), FormatBytes(n.TotalBytes),
				ratioStr, FormatBPS(n.AvgTotalBPS), FormatBPS(n.P95TotalBPS), peakStr)
		}
	}
	b.WriteString("\n")

	// Daily Traffic Trend
	if len(d.DailyTraffic) > 0 {
		if zh {
			fmt.Fprintf(&b, "### 每日流量趋势（%s）\n\n", trafficLabelZh)
			b.WriteString("| 日期 | 下行流量 | 上行流量 | 合计流量 | 活跃节点数 |\n|---|---:|---:|---:|---:|\n")
		} else {
			fmt.Fprintf(&b, "### Daily Traffic Trend (%s)\n\n", trafficLabelEn)
			b.WriteString("| Date | Down (Rx) | Up (Tx) | Total | Active Nodes |\n|---|---:|---:|---:|---:|\n")
		}
		for _, day := range d.DailyTraffic {
			if day.TotalBytes == 0 && day.ActiveNodeCount == 0 && len(d.DailyTraffic) > 14 {
				continue
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %d |\n",
				day.Date, FormatBytes(day.RxBytes), FormatBytes(day.TxBytes), FormatBytes(day.TotalBytes), day.ActiveNodeCount)
		}
		b.WriteString("\n")
	}

	// 3. Compute & Capacity
	if zh {
		b.WriteString("## 3. 计算资源与容量水位\n\n")
		b.WriteString("| 节点 | CPU (均值/P95/峰值) | 内存 (均值/P95/峰值) | 最低可用内存 | 磁盘占用 / 变化 | Load1 (均值/峰值) | 实际样本区间 |\n")
		b.WriteString("|---|---|---|---|---|---|---|\n")
	} else {
		b.WriteString("## 3. Compute & Capacity\n\n")
		b.WriteString("| Node | CPU (Avg/P95/Max) | Mem (Avg/P95/Max) | Min MemAvail | Disk / Delta | Load1 (Avg/Max) | Observed Span |\n")
		b.WriteString("|---|---|---|---|---|---|---|\n")
	}
	for _, n := range d.Nodes {
		minAvail := "—"
		if n.IsNetwork && n.MinMemAvailBytes > 0 {
			minAvail = FormatBytes(n.MinMemAvailBytes)
		}
		diskStr := "—"
		if n.DiskTotalBytes > 0 || n.DiskMax > 0 {
			sign := "+"
			if n.DiskDeltaPct < 0 {
				sign = ""
			}
			diskStr = fmt.Sprintf("%.1f%% (%s%.1f%%)", n.DiskEndPct, sign, n.DiskDeltaPct)
		}
		spanStr := "—"
		if n.Samples > 0 {
			spanStr = fmt.Sprintf("%s ~ %s", fmtTS(n.FirstSampleTS), fmtTS(n.LastSampleTS))
		}
		fmt.Fprintf(&b, "| %s | %.1f%% / %.1f%% / %.1f%% | %.1f%% / %.1f%% / %.1f%% | %s | %s | %.2f / %.2f | %s |\n",
			mdEsc(n.Name), n.CPUAvg, n.CPUP95, n.CPUMax,
			n.MemAvg, n.MemP95, n.MemMax, minAvail, diskStr, n.Load1Avg, n.Load1Max, spanStr)
	}
	b.WriteString("\n")

	// 4. Network & Campus Anti-Detection Audit
	if len(d.RouterAudits) > 0 {
		if zh {
			b.WriteString("## 4. 网络设备与校园网防封专项\n\n")
		} else {
			b.WriteString("## 4. Network Devices & Campus Guard Audit\n\n")
		}
		for _, r := range d.RouterAudits {
			fmt.Fprintf(&b, "### %s (%s)\n\n", mdEsc(r.Name), RoleLabel(r.Role, zh))
			if r.HasCampusGuards {
				srcNote := ""
				if r.GuardComplianceSource == "snapshot_fallback" {
					if zh {
						srcNote = "（基于当前快照兜底，升级后将按小时级历史采样精确统计）"
					} else {
						srcNote = " (snapshot fallback; hourly historical tracking active after upgrade)"
					}
				}
				if zh {
					fmt.Fprintf(&b, "- **防封护盾 4 项综合合规率**：`%.2f%%`%s\n", r.GuardCompliancePct, srcNote)
					fmt.Fprintf(&b, "- **双核 SoftIRQ 软中断**：CPU0 均值 `%.1f%%` / 峰值 `%.1f%%` · CPU1 均值 `%.1f%%` / 峰值 `%.1f%%`\n",
						r.CPU0SoftIRQAvg, r.CPU0SoftIRQMax, r.CPU1SoftIRQAvg, r.CPU1SoftIRQMax)
					fmt.Fprintf(&b, "- **Conntrack 连接跟踪**：均值 `%.0f` · P95 `%.0f` · 峰值 `%d`（上限 %d，预警线 4,000）\n",
						r.ConntrackAvg, r.ConntrackP95, r.ConntrackMax, r.ConntrackLimit)
				} else {
					fmt.Fprintf(&b, "- **4-Guard Compliance Rate**: `%.2f%%`%s\n", r.GuardCompliancePct, srcNote)
					fmt.Fprintf(&b, "- **Dual-Core SoftIRQ**: CPU0 avg `%.1f%%` / max `%.1f%%` · CPU1 avg `%.1f%%` / max `%.1f%%`\n",
						r.CPU0SoftIRQAvg, r.CPU0SoftIRQMax, r.CPU1SoftIRQAvg, r.CPU1SoftIRQMax)
					fmt.Fprintf(&b, "- **Conntrack**: Avg `%.0f` · P95 `%.0f` · Peak `%d` (limit %d, warn 4,000)\n",
						r.ConntrackAvg, r.ConntrackP95, r.ConntrackMax, r.ConntrackLimit)
				}
			}
			if r.HasWifiRadio {
				if zh {
					fmt.Fprintf(&b, "- **5G 射频在线率**：`%.2f%%`（SSID: `%s`）\n", r.WifiRadioOnlinePct, r.WifiSSID)
					fmt.Fprintf(&b, "- **在线终端数**：均值 `%.1f` 台 · 峰值 `%d` 台\n", r.WifiClientsAvg, r.WifiClientsMax)
					fmt.Fprintf(&b, "- **终端信号强度 (RSSI)**：中位数 `%.1f dBm` · 最差 `%.1f dBm`\n", r.WifiSignalMedianDBM, r.WifiSignalMinDBM)
				} else {
					fmt.Fprintf(&b, "- **5G Radio Online Rate**: `%.2f%%` (SSID: `%s`)\n", r.WifiRadioOnlinePct, r.WifiSSID)
					fmt.Fprintf(&b, "- **Connected Stations**: Avg `%.1f` · Peak `%d`\n", r.WifiClientsAvg, r.WifiClientsMax)
					fmt.Fprintf(&b, "- **Signal Strength (RSSI)**: Median `%.1f dBm` · Worst `%.1f dBm`\n", r.WifiSignalMedianDBM, r.WifiSignalMinDBM)
				}
			}
			if r.MinMemAvailBytes > 0 || r.TempMaxC > 0 {
				if zh {
					fmt.Fprintf(&b, "- **最低可用内存**：`%s` · **温度均值/峰值**：`%.1f°C / %.1f°C`\n\n",
						FormatBytes(r.MinMemAvailBytes), r.TempAvgC, r.TempMaxC)
				} else {
					fmt.Fprintf(&b, "- **Min MemAvailable**: `%s` · **Temp Avg/Max**: `%.1f°C / %.1f°C`\n\n",
						FormatBytes(r.MinMemAvailBytes), r.TempAvgC, r.TempMaxC)
				}
			}
			if len(r.TopDevices) > 0 {
				if zh {
					fmt.Fprintf(&b, "#### 局域网终端流量排行 Top %d（快照截至 %s）\n\n", len(r.TopDevices), fmtTS(r.TopDevicesSnapshotTS))
					b.WriteString("| 终端名称 | IP / MAC | 累计下行 | 累计上行 | 累计总流量 | 占比 |\n|---|---|---:|---:|---:|---:|\n")
				} else {
					fmt.Fprintf(&b, "#### LAN Client Traffic Top %d (Snapshot %s)\n\n", len(r.TopDevices), fmtTS(r.TopDevicesSnapshotTS))
					b.WriteString("| Client | IP / MAC | Down (Rx) | Up (Tx) | Total | Share |\n|---|---|---:|---:|---:|---:|\n")
				}
				for _, dev := range r.TopDevices {
					idStr := dev.IP
					if idStr == "" {
						idStr = "—"
					}
					if dev.MAC != "" && dev.MAC != "_other" && dev.MAC != dev.IP {
						idStr += " · " + dev.MAC
					}
					fmt.Fprintf(&b, "| %s | `%s` | %s | %s | %s | %.1f%% |\n",
						mdEsc(dev.Name), idStr, FormatBytes(dev.RxBytes), FormatBytes(dev.TxBytes), FormatBytes(dev.TotalBytes), dev.SharePct)
				}
				b.WriteString("\n")
			}
		}
	}

	// 5. Availability, Probes & Incidents
	if zh {
		b.WriteString("## 5. 可用性、拨测与告警复盘\n\n")
	} else {
		b.WriteString("## 5. Availability, Synthetic Probes & Incidents\n\n")
	}
	if len(d.Probes) > 0 {
		if zh {
			b.WriteString("### 站点与证书拨测\n\n")
			b.WriteString("| 名称 | 类型 | 可用率 (SLA) | 检测次数 | 均值 / P95 延迟 | SSL 证书状态 |\n|---|---|---:|---:|---|---|\n")
		} else {
			b.WriteString("### Synthetic Probes & SSL\n\n")
			b.WriteString("| Name | Type | Uptime SLA | Checks | Avg / P95 Latency | TLS Certificate |\n|---|---|---:|---:|---|---|\n")
		}
		for _, p := range d.Probes {
			tlsStr := "—"
			if p.HasTLS {
				if p.CertExpiring {
					if zh {
						tlsStr = fmt.Sprintf("临期预警（剩余 %d 天）", p.TLSDaysLeft)
					} else {
						tlsStr = fmt.Sprintf("Expiring (%dd left)", p.TLSDaysLeft)
					}
				} else {
					if zh {
						tlsStr = fmt.Sprintf("正常（剩余 %d 天）", p.TLSDaysLeft)
					} else {
						tlsStr = fmt.Sprintf("OK (%dd left)", p.TLSDaysLeft)
					}
				}
			}
			fmt.Fprintf(&b, "| %s | %s | %.2f%% | %d/%d | %.0f ms / %.0f ms | %s |\n",
				mdEsc(p.Name), strings.ToUpper(p.Type), p.UptimeSLAPct, p.ChecksOK, p.ChecksTotal, p.AvgLatencyMS, p.P95LatencyMS, tlsStr)
		}
		b.WriteString("\n")
	}

	if zh {
		b.WriteString("### 告警与故障事件复盘\n\n")
		fmt.Fprintf(&b, "- 周期总告警：**%d**（严重 %d / 警告 %d），已恢复 %d / 活跃中 %d，平均恢复时长 MTTR：**%s**\n",
			d.IncidentAudit.Total, d.IncidentAudit.Critical, d.IncidentAudit.Warning,
			d.IncidentAudit.Resolved, d.IncidentAudit.Open, FormatDuration(d.IncidentAudit.AvgMTTRSec, true))
	} else {
		b.WriteString("### Incidents & Fault Review\n\n")
		fmt.Fprintf(&b, "- Total Incidents: **%d** (%d Critical / %d Warning), %d Resolved / %d Active, Avg MTTR: **%s**\n",
			d.IncidentAudit.Total, d.IncidentAudit.Critical, d.IncidentAudit.Warning,
			d.IncidentAudit.Resolved, d.IncidentAudit.Open, FormatDuration(d.IncidentAudit.AvgMTTRSec, false))
	}

	if len(d.IncidentAudit.TopEntities) > 0 {
		parts := make([]string, 0, len(d.IncidentAudit.TopEntities))
		for _, e := range d.IncidentAudit.TopEntities {
			parts = append(parts, fmt.Sprintf("%s (%d)", e.Name, e.Count))
		}
		if zh {
			fmt.Fprintf(&b, "- 高频告警节点 Top：%s\n", strings.Join(parts, "、"))
		} else {
			fmt.Fprintf(&b, "- Top Alerting Entities: %s\n", strings.Join(parts, ", "))
		}
	}
	if len(d.IncidentAudit.TopRules) > 0 {
		parts := make([]string, 0, len(d.IncidentAudit.TopRules))
		for _, r := range d.IncidentAudit.TopRules {
			parts = append(parts, fmt.Sprintf("%s (%d)", r.Name, r.Count))
		}
		if zh {
			fmt.Fprintf(&b, "- 高频触发规则 Top：%s\n", strings.Join(parts, "、"))
		} else {
			fmt.Fprintf(&b, "- Top Triggered Rules: %s\n", strings.Join(parts, ", "))
		}
	}
	b.WriteString("\n")

	if len(d.IncidentAudit.KeyEvents) > 0 {
		if zh {
			b.WriteString("| 级别 | 状态 | 对象 | 告警标题 | 触发时间 | 恢复耗时 |\n|---|---|---|---|---|---|\n")
		} else {
			b.WriteString("| Severity | Status | Entity | Title | Triggered | MTTR |\n|---|---|---|---|---|---|\n")
		}
		for _, ev := range d.IncidentAudit.KeyEvents {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				strings.ToUpper(ev.Severity), ev.Status, mdEsc(ev.EntityName), mdEsc(ev.Title),
				fmtTS(ev.TriggeredAt), FormatDuration(ev.MTTRSec, zh))
		}
		b.WriteString("\n")
	}

	return b.String()
}

func scopeLabel(scope string, zh bool) string {
	switch scope {
	case "hosts":
		if zh {
			return "仅主机与容器"
		}
		return "Hosts & Containers Only"
	case "network":
		if zh {
			return "仅网络设备"
		}
		return "Network Devices Only"
	case "custom":
		if zh {
			return "指定节点"
		}
		return "Custom Selection"
	default:
		if zh {
			return "全部资产"
		}
		return "All Assets"
	}
}

func mdEsc(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ")
}
