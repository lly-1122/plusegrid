import type { AlertRule, Incident } from '../types/monitor';
import type { Locale } from './index';

const BUILTIN_RULE_ZH: Record<string, string> = {
  'Host Offline': '主机离线告警',
  'High Host CPU': '主机 CPU 使用率过高',
  'High Host Memory': '主机内存使用率过高',
  'High Host Disk Usage': '主机磁盘占用过高',
  'Container Abnormal State': '容器运行状态异常',
  'Probe Target Down': '拨测目标不可达',
  'TLS Certificate Expiring Soon': 'TLS 证书即将到期',
  'Router High Conntrack Entries': '路由器 Conntrack 连接数过高',
  'Router High Core SoftIRQ': '路由器单核 SoftIRQ 软中断过高',
  'Router Anti-Detection / Campus Guard Degraded': '路由器防封 / 校园网护盾异常',
};

const METRIC_EN_TO_ZH: Record<string, string> = {
  CPU: 'CPU',
  Memory: '内存',
  Disk: '磁盘',
};

const METRIC_ZH_TO_EN: Record<string, string> = {
  CPU: 'CPU',
  内存: 'Memory',
  磁盘: 'Disk',
};

function formatDurationTokensZh(raw: string): string {
  return raw
    .replace(/(\d+)d/g, '$1天')
    .replace(/(\d+)h/g, '$1小时')
    .replace(/(\d+)m/g, '$1分')
    .replace(/(\d+)s/g, '$1秒')
    .replace(/\s+/g, '');
}

function formatDurationTokensEn(raw: string): string {
  return raw
    .replace(/(\d+)天/g, '$1d ')
    .replace(/(\d+)小时/g, '$1h ')
    .replace(/(\d+)分/g, '$1m ')
    .replace(/(\d+)秒/g, '$1s ')
    .trim();
}

export function localizeRuleName(rule: Pick<AlertRule, 'name' | 'builtin'>, locale: Locale): string {
  if (locale === 'zh-CN' && rule.builtin) {
    return BUILTIN_RULE_ZH[rule.name] ?? rule.name;
  }
  return rule.name;
}

export function localizeRuleNameString(name: string, locale: Locale): string {
  if (locale === 'zh-CN') {
    return BUILTIN_RULE_ZH[name] ?? name;
  }
  return name;
}

export function localizeIncidentText(
  inc: Pick<Incident, 'title' | 'summary'>,
  locale: Locale,
  isNetwork = false,
): { title: string; summary: string } {
  if (locale === 'zh-CN') {
    let title = translateTitleToZh(inc.title);
    let summary = translateSummaryToZh(inc.summary);
    if (isNetwork) {
      title = title.replace(/^主机离线：/, '设备离线：');
      summary = summary.replace(/^主机 /, '网络设备 ');
    }
    return { title, summary };
  }
  let title = translateTitleToEn(inc.title);
  let summary = translateSummaryToEn(inc.summary);
  if (isNetwork) {
    title = title.replace(/^Host offline:/, 'Device offline:');
    summary = summary.replace(/^Host /, 'Device ');
  }
  return { title, summary };
}

function translateTitleToZh(raw: string): string {
  let m: RegExpMatchArray | null;

  if ((m = raw.match(/^Host offline:\s*(.+)$/))) {
    return `主机离线：${m[1]}`;
  }
  if ((m = raw.match(/^High (CPU|Memory|Disk) usage on (.+) \(([\d.]+%)\)$/))) {
    return `${METRIC_EN_TO_ZH[m[1]] ?? m[1]} 使用率过高：${m[2]}（${m[3]}）`;
  }
  if ((m = raw.match(/^High conntrack on (.+) \((\d+)\)$/))) {
    return `连接跟踪水位过高：${m[1]}（${m[2]}）`;
  }
  if ((m = raw.match(/^High SoftIRQ on (.+) \(([\d.]+%)\)$/))) {
    return `软中断负载过高：${m[1]}（${m[2]}）`;
  }
  if ((m = raw.match(/^Router guard degraded on (.+?):\s*(.+)$/))) {
    return `路由防封护盾异常：${m[1]}（${m[2]}）`;
  }
  if ((m = raw.match(/^Container (.+) is (restarting|dead)$/i))) {
    const st = m[2].toLowerCase() === 'restarting' ? '重启中' : '已死亡';
    return `容器状态异常：${m[1]}（${st}）`;
  }
  if ((m = raw.match(/^Probe down:\s*(.+)$/))) {
    return `拨测不可达：${m[1]}`;
  }
  if ((m = raw.match(/^TLS certificate expired:\s*(.+) \((-?\d+)d\)$/))) {
    return `TLS 证书已过期：${m[1]}（${m[2]} 天）`;
  }
  if ((m = raw.match(/^TLS certificate expiring soon:\s*(.+) \((\d+)d left\)$/))) {
    return `TLS 证书即将到期：${m[1]}（剩余 ${m[2]} 天）`;
  }
  return raw;
}

function translateSummaryToZh(raw: string): string {
  let m: RegExpMatchArray | null;

  if ((m = raw.match(/^Host (.+) has not reported for (.+) \(threshold (\d+)s\)$/))) {
    return `主机 ${m[1]} 已超过 ${formatDurationTokensZh(m[2])} 未上报心跳（离线阈值 ${m[3]} 秒）`;
  }
  if ((m = raw.match(/^(CPU|Memory|Disk) usage on (.+) reached ([\d.]+%) \(threshold >= ([\d.]+%)\)$/))) {
    return `主机 ${m[2]} 的 ${METRIC_EN_TO_ZH[m[1]] ?? m[1]} 使用率达到 ${m[3]}（阈值 ≥ ${m[4]}）`;
  }
  if ((m = raw.match(/^Conntrack entries on (.+) reached (\d+) \/ (\d+) \(threshold >= (\d+)\)$/))) {
    return `路由器 ${m[1]} 的 Conntrack 连接数达到 ${m[2]} / ${m[3]}（阈值 ≥ ${m[4]}）`;
  }
  if (
    (m = raw.match(
      /^Peak core SoftIRQ on (.+) reached ([\d.]+%) \(CPU0 ([\d.]+%) \/ CPU1 ([\d.]+%), threshold >= ([\d.]+%)\)$/,
    ))
  ) {
    return `路由器 ${m[1]} 单核 SoftIRQ 峰值达到 ${m[2]}（CPU0 ${m[3]} / CPU1 ${m[4]}，阈值 ≥ ${m[5]}）`;
  }
  if ((m = raw.match(/^Anti-detection \/ campus guard failed on (.+?):\s*(.+)$/))) {
    return `路由器 ${m[1]} 检测到校园网 / 防封护盾异常：${m[2]}`;
  }
  if ((m = raw.match(/^Container (.+) on (.+) entered abnormal state "([^"]+)" \((.*)\)$/))) {
    const st =
      m[3].toLowerCase() === 'restarting'
        ? '重启中'
        : m[3].toLowerCase() === 'dead'
          ? '已死亡'
          : m[3];
    return m[4]
      ? `主机 ${m[2]} 上的容器 ${m[1]} 进入异常状态「${st}」（${m[4]}）`
      : `主机 ${m[2]} 上的容器 ${m[1]} 进入异常状态「${st}」`;
  }
  if ((m = raw.match(/^(.+) \((.+)\) is DOWN after (\d+) consecutive failures(?::\s*(.+))?$/))) {
    return m[4]
      ? `${m[1]}（${m[2]}）连续 ${m[3]} 次检测失败：${m[4]}`
      : `${m[1]}（${m[2]}）连续 ${m[3]} 次检测失败`;
  }
  if (
    (m = raw.match(
      /^TLS certificate for (.+) \((.+)\) is expired \((-?\d+) days left; threshold <= (\d+)d\)$/,
    ))
  ) {
    return `${m[1]}（${m[2]}）的 TLS 证书已过期（剩余 ${m[3]} 天，阈值 ≤ ${m[4]} 天）`;
  }
  if (
    (m = raw.match(
      /^TLS certificate for (.+) \((.+)\) expires in (\d+) days \(threshold <= (\d+)d\)$/,
    ))
  ) {
    return `${m[1]}（${m[2]}）的 TLS 证书将在 ${m[3]} 天后到期（阈值 ≤ ${m[4]} 天）`;
  }
  return raw;
}

function translateTitleToEn(raw: string): string {
  let m: RegExpMatchArray | null;

  if ((m = raw.match(/^主机离线：(.+)$/))) {
    return `Host offline: ${m[1]}`;
  }
  if ((m = raw.match(/^(CPU|内存|磁盘) 使用率过高：(.+)（([\d.]+%)）$/))) {
    return `High ${METRIC_ZH_TO_EN[m[1]] ?? m[1]} usage on ${m[2]} (${m[3]})`;
  }
  if ((m = raw.match(/^连接跟踪水位过高：(.+)（(\d+)）$/))) {
    return `High conntrack on ${m[1]} (${m[2]})`;
  }
  if ((m = raw.match(/^软中断负载过高：(.+)（([\d.]+%)）$/))) {
    return `High SoftIRQ on ${m[1]} (${m[2]})`;
  }
  if ((m = raw.match(/^路由防封护盾异常：(.+)（(.+)）$/))) {
    return `Router guard degraded on ${m[1]}: ${m[2]}`;
  }
  if ((m = raw.match(/^容器状态异常：(.+)（(重启中|已死亡)）$/))) {
    return `Container ${m[1]} is ${m[2] === '重启中' ? 'restarting' : 'dead'}`;
  }
  if ((m = raw.match(/^拨测不可达：(.+)$/))) {
    return `Probe down: ${m[1]}`;
  }
  if ((m = raw.match(/^TLS 证书已过期：(.+)（(-?\d+) 天）$/))) {
    return `TLS certificate expired: ${m[1]} (${m[2]}d)`;
  }
  if ((m = raw.match(/^TLS 证书即将到期：(.+)（剩余 (\d+) 天）$/))) {
    return `TLS certificate expiring soon: ${m[1]} (${m[2]}d left)`;
  }
  return raw;
}

function translateSummaryToEn(raw: string): string {
  let m: RegExpMatchArray | null;

  if ((m = raw.match(/^主机 (.+) 已超过 (.+) 未上报心跳（离线阈值 (\d+) 秒）$/))) {
    return `Host ${m[1]} has not reported for ${formatDurationTokensEn(m[2])} (threshold ${m[3]}s)`;
  }
  if ((m = raw.match(/^主机 (.+) 的 (CPU|内存|磁盘) 使用率达到 ([\d.]+%)（阈值 ≥ ([\d.]+%)）$/))) {
    return `${METRIC_ZH_TO_EN[m[2]] ?? m[2]} usage on ${m[1]} reached ${m[3]} (threshold >= ${m[4]})`;
  }
  if ((m = raw.match(/^路由器 (.+) 的 Conntrack 连接数达到 (\d+) \/ (\d+)（阈值 ≥ (\d+)）$/))) {
    return `Conntrack entries on ${m[1]} reached ${m[2]} / ${m[3]} (threshold >= ${m[4]})`;
  }
  if (
    (m = raw.match(
      /^路由器 (.+) 单核 SoftIRQ 峰值达到 ([\d.]+%)（CPU0 ([\d.]+%) \/ CPU1 ([\d.]+%)，阈值 ≥ ([\d.]+%)）$/,
    ))
  ) {
    return `Peak core SoftIRQ on ${m[1]} reached ${m[2]} (CPU0 ${m[3]} / CPU1 ${m[4]}, threshold >= ${m[5]})`;
  }
  if ((m = raw.match(/^路由器 (.+) 检测到校园网 \/ 防封护盾异常：(.+)$/))) {
    return `Anti-detection / campus guard failed on ${m[1]}: ${m[2]}`;
  }
  if ((m = raw.match(/^主机 (.+) 上的容器 (.+) 进入异常状态「([^」]+)」(?:（(.*)）)?$/))) {
    const st = m[3] === '重启中' ? 'restarting' : m[3] === '已死亡' ? 'dead' : m[3];
    return `Container ${m[2]} on ${m[1]} entered abnormal state "${st}"${m[4] ? ` (${m[4]})` : ''}`;
  }
  if ((m = raw.match(/^(.+)（(.+)）连续 (\d+) 次检测失败(?:：(.+))?$/))) {
    return m[4]
      ? `${m[1]} (${m[2]}) is DOWN after ${m[3]} consecutive failures: ${m[4]}`
      : `${m[1]} (${m[2]}) is DOWN after ${m[3]} consecutive failures`;
  }
  if ((m = raw.match(/^(.+)（(.+)）的 TLS 证书已过期（剩余 (-?\d+) 天，阈值 ≤ (\d+) 天）$/))) {
    return `TLS certificate for ${m[1]} (${m[2]}) is expired (${m[3]} days left; threshold <= ${m[4]}d)`;
  }
  if ((m = raw.match(/^(.+)（(.+)）的 TLS 证书将在 (\d+) 天后到期（阈值 ≤ (\d+) 天）$/))) {
    return `TLS certificate for ${m[1]} (${m[2]}) expires in ${m[3]} days (threshold <= ${m[4]}d)`;
  }
  return raw;
}
