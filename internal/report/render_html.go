package report

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"math"
	"strings"
	"time"
)

type htmlViewModel struct {
	Data             *ReportData
	Zh               bool
	Title            string
	PeriodStr        string
	WindowStr        string
	GeneratedStr     string
	ScopeStr         string
	TotalTrafficStr  string
	TotalRxStr       string
	TotalTxStr       string
	MTTRStr          string
	DailySVG         template.HTML
	NodeShareSVG     template.HTML
	ShowDailyTable   []DailyTrafficPoint
}

// RenderHTML generates a standalone, self-contained HTML report with inline SVG charts
// and @media print A4 PDF styling.
func RenderHTML(d *ReportData) ([]byte, error) {
	zh := IsZh(d.Lang)
	fmtTS := func(ts int64) string {
		if ts <= 0 {
			return "—"
		}
		return time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04")
	}

	title := "PulseGrid 运维与流量分析报告"
	if !zh {
		title = "PulseGrid Operations & Traffic Audit Report"
	}

	// Keep daily table focused when showing 30d with mostly empty leading days
	visibleDaily := make([]DailyTrafficPoint, 0, len(d.DailyTraffic))
	for _, pt := range d.DailyTraffic {
		if pt.TotalBytes > 0 || pt.ActiveNodeCount > 0 || len(d.DailyTraffic) <= 14 {
			visibleDaily = append(visibleDaily, pt)
		}
	}

	vm := htmlViewModel{
		Data:            d,
		Zh:              zh,
		Title:           title,
		PeriodStr:       fmt.Sprintf("%s ~ %s", fmtTS(d.FromTS), fmtTS(d.ToTS)),
		WindowStr:       FormatDuration(d.WindowSec, zh),
		GeneratedStr:    fmtTS(d.GeneratedAt),
		ScopeStr:        scopeLabel(d.Scope, zh),
		TotalTrafficStr: FormatBytes(d.Summary.TotalTrafficBytes),
		TotalRxStr:      FormatBytes(d.Summary.TotalRxBytes),
		TotalTxStr:      FormatBytes(d.Summary.TotalTxBytes),
		MTTRStr:         FormatDuration(d.Summary.AvgMTTRSec, zh),
		DailySVG:        template.HTML(buildDailyTrafficSVG(d.DailyTraffic, zh)),
		NodeShareSVG:    template.HTML(buildNodeTrafficSVG(d.Nodes, zh)),
		ShowDailyTable:  visibleDaily,
	}

	var buf bytes.Buffer
	if err := reportHTMLTmpl.Execute(&buf, vm); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildDailyTrafficSVG(days []DailyTrafficPoint, zh bool) string {
	if len(days) == 0 {
		return ""
	}
	var maxBytes uint64
	for _, d := range days {
		if d.TotalBytes > maxBytes {
			maxBytes = d.TotalBytes
		}
	}
	if maxBytes == 0 {
		msg := "该统计区间内暂无有效流量记录"
		if !zh {
			msg = "No recorded traffic in this window"
		}
		return fmt.Sprintf(`<div class="empty-chart">%s</div>`, html.EscapeString(msg))
	}

	const (
		w     = 840.0
		h     = 210.0
		padL  = 66.0
		padR  = 16.0
		padT  = 18.0
		padB  = 34.0
	)
	plotW := w - padL - padR
	plotH := h - padT - padB
	n := len(days)
	slotW := plotW / float64(n)
	barW := math.Min(26.0, math.Max(4.0, slotW*0.64))

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %.0f %.0f" class="chart-svg" role="img" aria-label="Daily Traffic">`, w, h)

	// Horizontal gridlines & Y labels (4 ticks: 0, 33%, 66%, 100%)
	for i := 0; i <= 3; i++ {
		frac := float64(i) / 3.0
		y := padT + plotH*(1.0-frac)
		val := uint64(math.Round(float64(maxBytes) * frac))
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="#e2e8f0" stroke-width="1" stroke-dasharray="3 3"/>`, padL, y, w-padR, y)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" font-size="10" fill="#64748b" font-family="ui-monospace,SFMono-Regular,monospace">%s</text>`,
			padL-8, y+3.5, html.EscapeString(FormatBytes(val)))
	}

	labelStep := 1
	if n > 20 {
		labelStep = 5
	} else if n > 10 {
		labelStep = 2
	}

	for i, d := range days {
		cx := padL + (float64(i)+0.5)*slotW
		x := cx - barW/2

		rxH := (float64(d.RxBytes) / float64(maxBytes)) * plotH
		txH := (float64(d.TxBytes) / float64(maxBytes)) * plotH
		if d.RxBytes > 0 && rxH < 1.5 {
			rxH = 1.5
		}
		if d.TxBytes > 0 && txH < 1.5 {
			txH = 1.5
		}
		if rxH+txH > plotH {
			scale := plotH / (rxH + txH)
			rxH *= scale
			txH *= scale
		}

		yRx := padT + plotH - rxH
		yTx := yRx - txH

		tip := fmt.Sprintf("%s | ↓ %s | ↑ %s | Total %s", d.Date, FormatBytes(d.RxBytes), FormatBytes(d.TxBytes), FormatBytes(d.TotalBytes))
		fmt.Fprintf(&b, `<g><title>%s</title>`, html.EscapeString(tip))
		if rxH > 0 {
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="1.5" fill="#10b981"/>`, x, yRx, barW, rxH)
		}
		if txH > 0 {
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="1.5" fill="#0ea5e9"/>`, x, yTx, barW, txH)
		}
		b.WriteString(`</g>`)

		if i == 0 || i == n-1 || i%labelStep == 0 {
			shortDate := d.Date
			if len(shortDate) == 10 {
				shortDate = shortDate[5:] // MM-DD
			}
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="10" fill="#64748b" font-family="ui-monospace,SFMono-Regular,monospace">%s</text>`,
				cx, h-12, html.EscapeString(shortDate))
		}
	}

	// Baseline
	fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="#cbd5e1" stroke-width="1"/>`, padL, padT+plotH, w-padR, padT+plotH)
	b.WriteString(`</svg>`)
	return b.String()
}

func buildNodeTrafficSVG(nodes []NodeReport, zh bool) string {
	if len(nodes) == 0 {
		return ""
	}
	var maxB uint64
	for _, n := range nodes {
		if n.TotalBytes > maxB {
			maxB = n.TotalBytes
		}
	}
	if maxB == 0 {
		return ""
	}

	const (
		w     = 840.0
		rowH  = 30.0
		padL  = 235.0
		padR  = 110.0
		padT  = 10.0
		padB  = 10.0
	)
	h := padT + padB + float64(len(nodes))*rowH
	barAreaW := w - padL - padR

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %.0f %.0f" class="chart-svg" role="img" aria-label="Node Traffic Breakdown">`, w, h)
	for i, n := range nodes {
		y := padT + float64(i)*rowH
		cy := y + rowH/2 + 4
		label := n.Name
		if len([]rune(label)) > 30 {
			r := []rune(label)
			label = string(r[:29]) + "…"
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" font-size="11" font-weight="500" fill="#1e293b">%s</text>`,
			padL-12, cy, html.EscapeString(label))

		// Track
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="14" rx="3" fill="#f1f5f9"/>`, padL, y+8, barAreaW)

		rxW := (float64(n.RxBytes) / float64(maxB)) * barAreaW
		txW := (float64(n.TxBytes) / float64(maxB)) * barAreaW
		if rxW > 0 {
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="14" rx="3" fill="#10b981"/>`, padL, y+8, rxW)
		}
		if txW > 0 {
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="14" rx="3" fill="#0ea5e9"/>`, padL+rxW, y+8, txW)
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="start" font-size="11" fill="#334155" font-family="ui-monospace,SFMono-Regular,monospace">%s</text>`,
			padL+barAreaW+10, cy, html.EscapeString(FormatBytes(n.TotalBytes)))
	}
	b.WriteString(`</svg>`)
	return b.String()
}

var reportHTMLFuncs = template.FuncMap{
	"fmtBytes":    FormatBytes,
	"fmtBPS":      FormatBPS,
	"fmtMbps":     FormatMbps,
	"fmtDur":      FormatDuration,
	"roleLabel":   RoleLabel,
	"fmtPct1":     func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
	"fmtPct2":     func(v float64) string { return fmt.Sprintf("%.2f%%", v) },
	"fmtF1":       func(v float64) string { return fmt.Sprintf("%.1f", v) },
	"fmtF2":       func(v float64) string { return fmt.Sprintf("%.2f", v) },
	"fmtSigned1":  func(v float64) string { return fmt.Sprintf("%+.1f%%", v) },
	"upper":       strings.ToUpper,
	"gtZero": func(v any) bool {
		switch x := v.(type) {
		case int:
			return x > 0
		case int64:
			return x > 0
		case uint64:
			return x > 0
		case float64:
			return x > 0
		default:
			return false
		}
	},
	"fmtTS": func(ts int64) string {
		if ts <= 0 {
			return "—"
		}
		return time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04")
	},
	"fmtShortTS": func(ts int64) string {
		if ts <= 0 {
			return "—"
		}
		return time.Unix(ts, 0).In(time.Local).Format("01-02 15:04")
	},
}

var reportHTMLTmpl = template.Must(template.New("pulsegrid_report").Funcs(reportHTMLFuncs).Parse(`<!DOCTYPE html>
<html lang="{{if .Zh}}zh-CN{{else}}en{{end}}">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>{{.Title}} · {{.PeriodStr}}</title>
<style>
  :root {
    --bg: #f8fafc;
    --card: #ffffff;
    --border: #e2e8f0;
    --border-strong: #cbd5e1;
    --text: #0f172a;
    --text-sec: #334155;
    --text-muted: #64748b;
    --rx: #059669;
    --tx: #0284c7;
    --warn: #d97706;
    --crit: #dc2626;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    background: var(--bg);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
    font-size: 13px;
    line-height: 1.55;
    -webkit-font-smoothing: antialiased;
  }
  .toolbar {
    position: sticky; top: 0; z-index: 20;
    background: #0f172a; color: #f8fafc;
    padding: 10px 24px;
    display: flex; align-items: center; justify-content: space-between; gap: 16px;
    border-bottom: 1px solid #1e293b;
  }
  .toolbar-meta { font-size: 12px; color: #cbd5e1; }
  .toolbar-meta strong { color: #ffffff; }
  .btn-print {
    background: #10b981; color: #022c22; border: none; border-radius: 8px;
    padding: 7px 14px; font-size: 12px; font-weight: 600; cursor: pointer;
  }
  .btn-print:hover { background: #34d399; }
  .container { max-width: 1040px; margin: 24px auto 48px; padding: 0 20px; }
  .report-header {
    background: var(--card); border: 1px solid var(--border); border-radius: 12px;
    padding: 22px 24px; margin-bottom: 18px;
    display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap;
  }
  .brand { font-size: 11px; font-weight: 700; letter-spacing: 0.08em; text-transform: uppercase; color: var(--rx); }
  h1 { margin: 4px 0 6px; font-size: 21px; font-weight: 700; letter-spacing: -0.01em; }
  .meta-line { font-size: 12px; color: var(--text-muted); }
  .header-right { text-align: right; font-size: 12px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
  .kpi-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin-bottom: 18px; }
  .kpi-card {
    background: var(--card); border: 1px solid var(--border); border-radius: 10px;
    padding: 14px 16px; break-inside: avoid;
  }
  .kpi-label { font-size: 11px; color: var(--text-muted); font-weight: 500; margin-bottom: 4px; }
  .kpi-val { font-size: 20px; font-weight: 700; font-variant-numeric: tabular-nums; color: var(--text); }
  .kpi-sub { font-size: 11px; color: var(--text-muted); margin-top: 4px; font-variant-numeric: tabular-nums; }
  .notice {
    background: #fffbeb; border: 1px solid #fde68a; color: #92400e;
    border-radius: 10px; padding: 10px 14px; font-size: 12px; margin-bottom: 18px;
  }
  .section {
    background: var(--card); border: 1px solid var(--border); border-radius: 12px;
    margin-bottom: 18px; overflow: hidden;
  }
  .section-head {
    padding: 12px 18px; border-bottom: 1px solid var(--border); background: #f8fafc;
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
  }
  .section-title { font-size: 13px; font-weight: 700; color: var(--text); margin: 0; }
  .section-sub { font-size: 11px; color: var(--text-muted); }
  .section-body { padding: 14px 18px; }
  .chart-wrap { margin-bottom: 14px; }
  .chart-legend { display: flex; gap: 14px; font-size: 11px; color: var(--text-muted); margin-bottom: 6px; }
  .dot { display: inline-block; width: 8px; height: 8px; border-radius: 2px; margin-right: 5px; vertical-align: middle; }
  .chart-svg { width: 100%; height: auto; display: block; }
  .empty-chart { padding: 20px; text-align: center; color: var(--text-muted); font-size: 12px; background: #f8fafc; border-radius: 8px; }
  .table-wrap { overflow-x: auto; }
  table { width: 100%; border-collapse: collapse; font-size: 12px; font-variant-numeric: tabular-nums; }
  th {
    text-align: left; padding: 8px 10px; font-size: 11px; font-weight: 600; color: var(--text-muted);
    background: #f8fafc; border-bottom: 1px solid var(--border); white-space: nowrap;
  }
  td { padding: 8px 10px; border-bottom: 1px solid #f1f5f9; color: var(--text-sec); vertical-align: middle; }
  tr:last-child td { border-bottom: none; }
  .num { text-align: right; white-space: nowrap; }
  .mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11px; }
  .strong { font-weight: 600; color: var(--text); }
  .muted { color: var(--text-muted); font-size: 11px; }
  .rx { color: var(--rx); font-weight: 600; }
  .tx { color: var(--tx); font-weight: 600; }
  .pill {
    display: inline-block; padding: 1px 7px; border-radius: 999px; font-size: 10px; font-weight: 600;
    border: 1px solid var(--border); background: #f8fafc; color: var(--text-sec); white-space: nowrap;
  }
  .pill-ok { background: #ecfdf5; border-color: #a7f3d0; color: #047857; }
  .pill-warn { background: #fffbeb; border-color: #fde68a; color: #b45309; }
  .pill-crit { background: #fef2f2; border-color: #fecaca; color: #b91c1c; }
  .router-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(360px, 1fr)); gap: 12px; }
  .router-box { border: 1px solid var(--border); border-radius: 10px; padding: 14px 16px; break-inside: avoid; }
  .router-box h3 { margin: 0 0 10px; font-size: 13px; display: flex; align-items: center; gap: 8px; }
  .kv-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px 14px; font-size: 12px; }
  .kv-k { font-size: 11px; color: var(--text-muted); }
  .kv-v { font-weight: 600; color: var(--text); font-variant-numeric: tabular-nums; }
  .footer { text-align: center; font-size: 11px; color: var(--text-muted); margin-top: 24px; }
  @media (max-width: 720px) {
    .kpi-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .header-right { text-align: left; }
  }
  @media print {
    @page { size: A4; margin: 12mm; }
    body { background: #ffffff; font-size: 11px; -webkit-print-color-adjust: exact; print-color-adjust: exact; }
    .toolbar { display: none !important; }
    .container { max-width: 100%; margin: 0; padding: 0; }
    .section, .report-header, .kpi-card { box-shadow: none; break-inside: avoid; }
    .section { page-break-inside: auto; }
    tr { break-inside: avoid; }
  }
</style>
</head>
<body>
  <div class="toolbar">
    <div class="toolbar-meta">
      <strong>{{.Title}}</strong> · {{.PeriodStr}}
    </div>
    <button class="btn-print" onclick="window.print()">
      {{if .Zh}}打印 / 另存为 PDF{{else}}Print / Save as PDF{{end}}
    </button>
  </div>

  <div class="container">
    <header class="report-header">
      <div>
        <div class="brand">PulseGrid Observability</div>
        <h1>{{.Title}}</h1>
        <div class="meta-line">
          {{if .Zh}}统计区间：{{else}}Period: {{end}}<span class="mono">{{.PeriodStr}}</span> ({{.Data.Timezone}} · {{.WindowStr}})
          · {{if .Zh}}资产范围：{{else}}Scope: {{end}}{{.ScopeStr}}
        </div>
      </div>
      <div class="header-right">
        <div>{{if .Zh}}生成时间{{else}}Generated{{end}}: {{.GeneratedStr}}</div>
        <div>PulseGrid {{.Data.Version}}</div>
      </div>
    </header>

    <!-- 1. Executive Summary -->
    <div class="kpi-grid">
      <div class="kpi-card">
        <div class="kpi-label">{{if .Zh}}纳管节点与在线率 (SLA){{else}}Nodes & Availability (SLA){{end}}</div>
        <div class="kpi-val">{{fmtPct2 .Data.Summary.OverallSLAPct}}</div>
        <div class="kpi-sub">
          {{if .Zh}}主机 {{.Data.Summary.HostNodes}} · 网络设备 {{.Data.Summary.NetworkNodes}}（当前在线 {{.Data.Summary.OnlineNodesNow}}/{{.Data.Summary.TotalNodes}}）{{else}}{{.Data.Summary.HostNodes}} Hosts · {{.Data.Summary.NetworkNodes}} Network ({{.Data.Summary.OnlineNodesNow}}/{{.Data.Summary.TotalNodes}} online){{end}}
        </div>
      </div>
      <div class="kpi-card">
        <div class="kpi-label">
          {{if eq .Data.Summary.TrafficBasis "gateway"}}
            {{if .Zh}}出口总流量（主路由基准）{{else}}Gateway Egress Traffic{{end}}
          {{else}}
            {{if .Zh}}所选节点接口合计{{else}}Selected Interfaces Sum{{end}}
          {{end}}
        </div>
        <div class="kpi-val">{{.TotalTrafficStr}}</div>
        <div class="kpi-sub">
          <span class="rx">↓ {{.TotalRxStr}}</span> · <span class="tx">↑ {{.TotalTxStr}}</span>
        </div>
      </div>
      <div class="kpi-card">
        <div class="kpi-label">{{if .Zh}}平均数据覆盖率{{else}}Avg Data Coverage{{end}}</div>
        <div class="kpi-val">{{fmtPct1 .Data.Summary.AvgDataCoveragePct}}</div>
        <div class="kpi-sub">
          {{if .Zh}}按实际采样时段积分，离线不外推{{else}}Strictly observed intervals only{{end}}
        </div>
      </div>
      <div class="kpi-card">
        <div class="kpi-label">{{if .Zh}}周期告警与平均恢复 (MTTR){{else}}Incidents & Avg MTTR{{end}}</div>
        <div class="kpi-val">{{.Data.Summary.IncidentsTotal}}</div>
        <div class="kpi-sub">
          {{if .Zh}}严重 {{.Data.Summary.IncidentsCritical}} · 警告 {{.Data.Summary.IncidentsWarning}} · MTTR {{.MTTRStr}}{{else}}{{.Data.Summary.IncidentsCritical}} Crit · {{.Data.Summary.IncidentsWarning}} Warn · MTTR {{.MTTRStr}}{{end}}
        </div>
      </div>
    </div>

    {{if .Data.Summary.HasPartialCoverage}}
    <div class="notice">
      {{if .Zh}}<strong>数据覆盖说明：</strong>部分节点在所选区间内为新接入或存在离线断档。各节点的「覆盖率」与「实际样本区间」已如实标注，累计流量仅对有效采样时段积分，严禁对离线空白期外推。{{else}}<strong>Data Coverage Notice:</strong> One or more nodes were recently onboarded or offline during parts of the window. Exact coverage percentages and observed sample spans are reported below; traffic totals integrate strictly over observed intervals without extrapolating offline gaps.{{end}}
    </div>
    {{end}}

    <!-- 2. Traffic & Bandwidth Audit -->
    <section class="section">
      <div class="section-head">
        <h2 class="section-title">{{if .Zh}}1. 流量与带宽审计{{else}}1. Traffic & Bandwidth Audit{{end}}</h2>
        <span class="section-sub">{{if .Zh}}累计下行 / 上行 · 均值 / P95 / 峰值带宽{{else}}Cumulative Rx/Tx · Avg / P95 / Peak Bandwidth{{end}}</span>
      </div>
      <div class="section-body">
        {{if .NodeShareSVG}}
        <div class="chart-wrap">
          <div class="chart-legend">
            <span><span class="dot" style="background:#10b981"></span>{{if .Zh}}累计下行 (↓ Rx){{else}}Downlink (↓ Rx){{end}}</span>
            <span><span class="dot" style="background:#0ea5e9"></span>{{if .Zh}}累计上行 (↑ Tx){{else}}Uplink (↑ Tx){{end}}</span>
          </div>
          {{.NodeShareSVG}}
        </div>
        {{end}}
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{{if .Zh}}节点{{else}}Node{{end}}</th>
                <th>{{if .Zh}}覆盖率 / SLA{{else}}Coverage / SLA{{end}}</th>
                <th class="num">{{if .Zh}}累计下行{{else}}Down (Rx){{end}}</th>
                <th class="num">{{if .Zh}}累计上行{{else}}Up (Tx){{end}}</th>
                <th class="num">{{if .Zh}}总流量{{else}}Total{{end}}</th>
                <th class="num">{{if .Zh}}上下行比{{else}}Down/Up{{end}}</th>
                <th class="num">{{if .Zh}}平均带宽{{else}}Avg BW{{end}}</th>
                <th class="num">{{if .Zh}}P95 带宽{{else}}P95 BW{{end}}</th>
                <th>{{if .Zh}}峰值带宽（发生时间）{{else}}Peak BW (Timestamp){{end}}</th>
              </tr>
            </thead>
            <tbody>
              {{range .Data.Nodes}}
              <tr>
                <td>
                  <div class="strong">{{.Name}} <span class="pill">{{roleLabel .Role $.Zh}}</span></div>
                  <div class="muted mono">{{if .PrimaryIP}}{{.PrimaryIP}}{{end}}{{if .WanInterface}} · {{.WanInterface}}{{end}}</div>
                </td>
                <td class="mono">{{fmtPct1 .DataCoveragePct}} / {{fmtPct1 .OnlineSLAPct}}</td>
                <td class="num rx">{{fmtBytes .RxBytes}}</td>
                <td class="num tx">{{fmtBytes .TxBytes}}</td>
                <td class="num strong">{{fmtBytes .TotalBytes}}</td>
                <td class="num muted">{{if gtZero .TotalBytes}}{{fmtF1 .RxSharePct}}% / {{fmtF1 .TxSharePct}}%{{else}}—{{end}}</td>
                <td class="num">{{fmtBPS .AvgTotalBPS}}</td>
                <td class="num">{{fmtBPS .P95TotalBPS}}</td>
                <td>
                  {{if gtZero .PeakTotalBPS}}
                  <span class="strong">{{fmtBPS .PeakTotalBPS}}</span> <span class="muted">({{fmtShortTS .PeakTotalTS}})</span>
                  {{else}}—{{end}}
                </td>
              </tr>
              {{else}}
              <tr><td colspan="9" class="muted" style="text-align:center;padding:18px;">{{if .Zh}}暂无节点数据{{else}}No nodes in scope{{end}}</td></tr>
              {{end}}
            </tbody>
          </table>
        </div>
      </div>
    </section>

    <!-- Daily Traffic Trend -->
    <section class="section">
      <div class="section-head">
        <h2 class="section-title">{{if .Zh}}2. 每日流量变化趋势{{else}}2. Daily Traffic Trend{{end}}</h2>
        <span class="section-sub">
          {{if eq .Data.Summary.TrafficBasis "gateway"}}
            {{if .Zh}}按自然日汇总 · 主路由出口基准（避免下游重复统计）{{else}}Per calendar day · Gateway egress basis (no downstream double-counting){{end}}
          {{else}}
            {{if .Zh}}按自然日汇总 · 所选节点接口合计（{{.Data.Timezone}}）{{else}}Per calendar day · Selected interfaces sum ({{.Data.Timezone}}){{end}}
          {{end}}
        </span>
      </div>
      <div class="section-body">
        <div class="chart-wrap">
          <div class="chart-legend">
            <span><span class="dot" style="background:#10b981"></span>{{if .Zh}}下行 (↓){{else}}Down (↓){{end}}</span>
            <span><span class="dot" style="background:#0ea5e9"></span>{{if .Zh}}上行 (↑){{else}}Up (↑){{end}}</span>
          </div>
          {{.DailySVG}}
        </div>
        {{if .ShowDailyTable}}
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{{if .Zh}}日期{{else}}Date{{end}}</th>
                <th class="num">{{if .Zh}}下行流量{{else}}Down (Rx){{end}}</th>
                <th class="num">{{if .Zh}}上行流量{{else}}Up (Tx){{end}}</th>
                <th class="num">{{if .Zh}}合计流量{{else}}Total{{end}}</th>
                <th class="num">{{if .Zh}}活跃节点数{{else}}Active Nodes{{end}}</th>
              </tr>
            </thead>
            <tbody>
              {{range .ShowDailyTable}}
              <tr>
                <td class="mono strong">{{.Date}}</td>
                <td class="num rx">{{fmtBytes .RxBytes}}</td>
                <td class="num tx">{{fmtBytes .TxBytes}}</td>
                <td class="num strong">{{fmtBytes .TotalBytes}}</td>
                <td class="num">{{.ActiveNodeCount}}</td>
              </tr>
              {{end}}
            </tbody>
          </table>
        </div>
        {{end}}
      </div>
    </section>

    <!-- 3. Compute & Capacity -->
    <section class="section">
      <div class="section-head">
        <h2 class="section-title">{{if .Zh}}3. 计算资源与容量水位{{else}}3. Compute & Capacity Utilization{{end}}</h2>
        <span class="section-sub">{{if .Zh}}CPU / 内存均值、P95 与峰值 · 路由器最低可用内存{{else}}CPU / Memory Avg, P95, Peak · Router Min MemAvailable{{end}}</span>
      </div>
      <div class="section-body">
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{{if .Zh}}节点{{else}}Node{{end}}</th>
                <th>CPU ({{if .Zh}}均值 / P95 / 峰值{{else}}Avg / P95 / Max{{end}})</th>
                <th>{{if .Zh}}内存 (均值 / P95 / 峰值){{else}}Memory (Avg / P95 / Max){{end}}</th>
                <th class="num">{{if .Zh}}最低可用内存{{else}}Min MemAvail{{end}}</th>
                <th>{{if .Zh}}磁盘占用 / 变化{{else}}Disk / Delta{{end}}</th>
                <th>Load1 ({{if .Zh}}均值 / 峰值{{else}}Avg / Max{{end}})</th>
                <th>{{if .Zh}}实际样本区间{{else}}Observed Span{{end}}</th>
              </tr>
            </thead>
            <tbody>
              {{range .Data.Nodes}}
              <tr>
                <td class="strong">{{.Name}}</td>
                <td class="mono">{{fmtPct1 .CPUAvg}} / {{fmtPct1 .CPUP95}} / {{fmtPct1 .CPUMax}}</td>
                <td class="mono">{{fmtPct1 .MemAvg}} / {{fmtPct1 .MemP95}} / {{fmtPct1 .MemMax}}</td>
                <td class="num mono">{{if and .IsNetwork (gtZero .MinMemAvailBytes)}}<span class="strong">{{fmtBytes .MinMemAvailBytes}}</span>{{else}}—{{end}}</td>
                <td class="mono">{{if or (gtZero .DiskTotalBytes) (gtZero .DiskMax)}}{{fmtPct1 .DiskEndPct}} <span class="muted">({{fmtSigned1 .DiskDeltaPct}})</span>{{else}}—{{end}}</td>
                <td class="mono">{{fmtF2 .Load1Avg}} / {{fmtF2 .Load1Max}}</td>
                <td class="mono muted">{{if gtZero .Samples}}{{fmtShortTS .FirstSampleTS}} ~ {{fmtShortTS .LastSampleTS}}{{else}}—{{end}}</td>
              </tr>
              {{end}}
            </tbody>
          </table>
        </div>
      </div>
    </section>

    <!-- 4. Network & Campus Anti-Detection Audit -->
    {{if .Data.RouterAudits}}
    <section class="section">
      <div class="section-head">
        <h2 class="section-title">{{if .Zh}}4. 网络设备与校园网防封专项{{else}}4. Network Devices & Campus Guard Audit{{end}}</h2>
        <span class="section-sub">{{if .Zh}}主路由防封合规、双核软中断与连接跟踪 · 5G AP 射频与信号{{else}}Gateway Anti-Detection, Dual-Core SoftIRQ & Conntrack · 5G AP Telemetry{{end}}</span>
      </div>
      <div class="section-body">
        <div class="router-grid">
          {{range .Data.RouterAudits}}
          <div class="router-box">
            <h3>{{.Name}} <span class="pill">{{roleLabel .Role $.Zh}}</span></h3>
            <div class="kv-grid">
              {{if .HasCampusGuards}}
              <div>
                <div class="kv-k">{{if $.Zh}}防封护盾 4 项合规率{{else}}4-Guard Compliance{{end}}</div>
                <div class="kv-v">
                  <span class="pill {{if ge .GuardCompliancePct 99.0}}pill-ok{{else if ge .GuardCompliancePct 95.0}}pill-warn{{else}}pill-crit{{end}}">{{fmtPct2 .GuardCompliancePct}}</span>
                </div>
              </div>
              <div>
                <div class="kv-k">{{if $.Zh}}Conntrack (P95 / 峰值){{else}}Conntrack (P95 / Peak){{end}}</div>
                <div class="kv-v">{{printf "%.0f" .ConntrackP95}} / {{.ConntrackMax}} <span class="muted">/ {{.ConntrackLimit}}</span></div>
              </div>
              <div>
                <div class="kv-k">CPU0 SoftIRQ ({{if $.Zh}}均值 / 峰值{{else}}Avg / Max{{end}})</div>
                <div class="kv-v">{{fmtPct1 .CPU0SoftIRQAvg}} / {{fmtPct1 .CPU0SoftIRQMax}}</div>
              </div>
              <div>
                <div class="kv-k">CPU1 SoftIRQ ({{if $.Zh}}均值 / 峰值{{else}}Avg / Max{{end}})</div>
                <div class="kv-v">{{fmtPct1 .CPU1SoftIRQAvg}} / {{fmtPct1 .CPU1SoftIRQMax}}</div>
              </div>
              {{end}}
              {{if .HasWifiRadio}}
              <div>
                <div class="kv-k">{{if $.Zh}}5G 射频在线率{{else}}5G Radio Uptime{{end}} {{if .WifiSSID}}({{.WifiSSID}}){{end}}</div>
                <div class="kv-v">
                  <span class="pill {{if ge .WifiRadioOnlinePct 99.0}}pill-ok{{else}}pill-warn{{end}}">{{fmtPct2 .WifiRadioOnlinePct}}</span>
                </div>
              </div>
              <div>
                <div class="kv-k">{{if $.Zh}}在线终端 (均值 / 峰值){{else}}5G Stations (Avg / Peak){{end}}</div>
                <div class="kv-v">{{fmtF1 .WifiClientsAvg}} / {{.WifiClientsMax}}</div>
              </div>
              <div>
                <div class="kv-k">{{if $.Zh}}无线信号 RSSI (中位 / 最差){{else}}RSSI (Median / Worst){{end}}</div>
                <div class="kv-v">{{fmtF1 .WifiSignalMedianDBM}} / {{fmtF1 .WifiSignalMinDBM}} dBm</div>
              </div>
              {{end}}
              <div>
                <div class="kv-k">{{if $.Zh}}最低可用内存 (Min MemAvail){{else}}Min MemAvailable{{end}}</div>
                <div class="kv-v">{{if gtZero .MinMemAvailBytes}}{{fmtBytes .MinMemAvailBytes}}{{else}}—{{end}}</div>
              </div>
              {{if gtZero .TempMaxC}}
              <div>
                <div class="kv-k">{{if $.Zh}}设备温度 (均值 / 峰值){{else}}Temperature (Avg / Max){{end}}</div>
                <div class="kv-v">{{fmtF1 .TempAvgC}}°C / {{fmtF1 .TempMaxC}}°C</div>
              </div>
              {{end}}
            </div>
          </div>
          {{end}}
        </div>
        {{range .Data.RouterAudits}}
        {{if .TopDevices}}
        <div style="margin-top:16px;border-top:1px solid var(--border);padding-top:14px;">
          <div style="display:flex;justify-content:space-between;align-items:baseline;margin-bottom:8px;gap:8px;flex-wrap:wrap;">
            <div class="strong" style="font-size:12px;">
              {{if $.Zh}}局域网终端流量排行 Top {{len .TopDevices}}（{{.Name}}）{{else}}LAN Client Traffic Top {{len .TopDevices}} ({{.Name}}){{end}}
            </div>
            <div class="muted">
              {{if $.Zh}}来源：主路由当前累计快照（截至 {{fmtTS .TopDevicesSnapshotTS}}）{{else}}Source: gateway cumulative snapshot (as of {{fmtTS .TopDevicesSnapshotTS}}){{end}}
            </div>
          </div>
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{{if $.Zh}}终端名称{{else}}Client{{end}}</th>
                  <th>IP / MAC</th>
                  <th class="num">{{if $.Zh}}累计下行{{else}}Down (Rx){{end}}</th>
                  <th class="num">{{if $.Zh}}累计上行{{else}}Up (Tx){{end}}</th>
                  <th class="num">{{if $.Zh}}累计总流量{{else}}Total{{end}}</th>
                  <th class="num">{{if $.Zh}}占比{{else}}Share{{end}}</th>
                </tr>
              </thead>
              <tbody>
                {{range .TopDevices}}
                <tr>
                  <td class="strong">{{.Name}}</td>
                  <td class="mono muted">{{if .IP}}{{.IP}}{{else}}—{{end}}{{if and .MAC (ne .MAC "_other") (ne .MAC .IP)}} · {{.MAC}}{{end}}</td>
                  <td class="num rx">{{fmtBytes .RxBytes}}</td>
                  <td class="num tx">{{fmtBytes .TxBytes}}</td>
                  <td class="num strong">{{fmtBytes .TotalBytes}}</td>
                  <td class="num mono muted">{{fmtPct1 .SharePct}}</td>
                </tr>
                {{end}}
              </tbody>
            </table>
          </div>
        </div>
        {{end}}
        {{end}}
      </div>
    </section>
    {{end}}

    <!-- 5. Probes & Incidents -->
    <section class="section">
      <div class="section-head">
        <h2 class="section-title">{{if .Zh}}5. 可用性、拨测与告警复盘{{else}}5. Availability, Synthetic Probes & Incidents{{end}}</h2>
        <span class="section-sub">{{if .Zh}}站点 SLA、SSL 证书到期巡检与故障复盘{{else}}Probe SLA, TLS Expiry & Fault Summary{{end}}</span>
      </div>
      <div class="section-body">
        {{if .Data.Probes}}
        <div class="table-wrap" style="margin-bottom:16px;">
          <table>
            <thead>
              <tr>
                <th>{{if .Zh}}拨测目标{{else}}Monitor{{end}}</th>
                <th>{{if .Zh}}类型{{else}}Type{{end}}</th>
                <th class="num">{{if .Zh}}可用率 (SLA){{else}}Uptime SLA{{end}}</th>
                <th class="num">{{if .Zh}}成功 / 总次数{{else}}OK / Total{{end}}</th>
                <th class="num">{{if .Zh}}均值 / P95 延迟{{else}}Avg / P95 Latency{{end}}</th>
                <th>{{if .Zh}}SSL 证书{{else}}TLS Cert{{end}}</th>
              </tr>
            </thead>
            <tbody>
              {{range .Data.Probes}}
              <tr>
                <td>
                  <div class="strong">{{.Name}}</div>
                  <div class="muted mono">{{.Target}}</div>
                </td>
                <td><span class="pill">{{upper .Type}}</span></td>
                <td class="num strong">{{fmtPct2 .UptimeSLAPct}}</td>
                <td class="num mono">{{.ChecksOK}} / {{.ChecksTotal}}</td>
                <td class="num mono">{{printf "%.0f" .AvgLatencyMS}} / {{printf "%.0f" .P95LatencyMS}} ms</td>
                <td>
                  {{if .HasTLS}}
                    <span class="pill {{if .CertExpiring}}pill-warn{{else}}pill-ok{{end}}">
                      {{if $.Zh}}剩余 {{.TLSDaysLeft}} 天{{else}}{{.TLSDaysLeft}}d left{{end}}
                    </span>
                  {{else}}—{{end}}
                </td>
              </tr>
              {{end}}
            </tbody>
          </table>
        </div>
        {{end}}

        <div style="display:flex;gap:16px;flex-wrap:wrap;margin-bottom:12px;font-size:12px;">
          <div><strong>{{if .Zh}}总告警：{{else}}Total: {{end}}</strong>{{.Data.IncidentAudit.Total}}</div>
          <div><span class="pill pill-crit">{{if .Zh}}严重{{else}}Critical{{end}} {{.Data.IncidentAudit.Critical}}</span></div>
          <div><span class="pill pill-warn">{{if .Zh}}警告{{else}}Warning{{end}} {{.Data.IncidentAudit.Warning}}</span></div>
          <div><strong>MTTR:</strong> {{.MTTRStr}}</div>
          {{if .Data.IncidentAudit.TopEntities}}
          <div class="muted">
            {{if .Zh}}高频节点：{{else}}Top Entities: {{end}}
            {{range $i, $e := .Data.IncidentAudit.TopEntities}}{{if $i}} · {{end}}{{$e.Name}} ({{$e.Count}}){{end}}
          </div>
          {{end}}
        </div>

        {{if .Data.IncidentAudit.KeyEvents}}
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{{if .Zh}}级别{{else}}Severity{{end}}</th>
                <th>{{if .Zh}}状态{{else}}Status{{end}}</th>
                <th>{{if .Zh}}对象{{else}}Entity{{end}}</th>
                <th>{{if .Zh}}告警标题{{else}}Title{{end}}</th>
                <th>{{if .Zh}}触发时间{{else}}Triggered{{end}}</th>
                <th class="num">{{if .Zh}}恢复耗时{{else}}MTTR{{end}}</th>
              </tr>
            </thead>
            <tbody>
              {{range .Data.IncidentAudit.KeyEvents}}
              <tr>
                <td><span class="pill {{if eq .Severity "critical"}}pill-crit{{else}}pill-warn{{end}}">{{upper .Severity}}</span></td>
                <td class="mono">{{.Status}}</td>
                <td class="strong">{{.EntityName}}</td>
                <td>{{.Title}}</td>
                <td class="mono muted">{{fmtTS .TriggeredAt}}</td>
                <td class="num mono">{{fmtDur .MTTRSec $.Zh}}</td>
              </tr>
              {{end}}
            </tbody>
          </table>
        </div>
        {{else}}
        <div class="empty-chart">{{if .Zh}}统计区间内无故障告警事件。{{else}}No incidents recorded during this period.{{end}}</div>
        {{end}}
      </div>
    </section>

    <div class="footer">
      Generated by PulseGrid {{.Data.Version}} · {{.GeneratedStr}} ({{.Data.Timezone}})
    </div>
  </div>
</body>
</html>
`))
