// Shared vocabulary for the alert rule and event tables. The two panels used to
// carry byte-identical copies; one module keeps a metric/severity rename from
// splitting them again.

export const metricLabels: Record<string, string> = {
  cpu: 'CPU',
  mem: '内存',
  disk: '根盘',
  load1: '负载 1m',
  load5: '负载 5m',
  load15: '负载 15m',
}

export const operatorLabels: Record<string, string> = {
  gt: '>',
  gte: '>=',
  lt: '<',
  lte: '<=',
}

export const severityLabels: Record<string, string> = {
  info: '提示',
  warning: '警告',
  critical: '严重',
}
