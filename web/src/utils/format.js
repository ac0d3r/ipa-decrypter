export function fmtTime(s, locale) {
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s || ''
  return d.toLocaleString(locale === 'zh' ? 'zh-CN' : 'en-US')
}

export function fmtSize(bytes) {
  const b = Number(bytes) || 0
  if (b < 1 << 20) return (b / 1024).toFixed(0) + ' KB'
  if (b < 1 << 30) return (b / (1 << 20)).toFixed(1) + ' MB'
  return (b / (1 << 30)).toFixed(1) + ' GB'
}

const STATUS_CLASS = {
  logged_in: 'ok',
  completed: 'ok',
  error: 'bad',
  failed: 'bad',
  needs_2fa: 'warn',
  queued: 'warn',
  downloading: 'warn',
  decrypting: 'warn',
}

/** Badge class for an account or task status. */
export function statusClass(status) {
  return STATUS_CLASS[status] || ''
}
