function normalizeStatusCodes(codes: number[]): number[] {
  const validCodes = codes.filter((code) => Number.isInteger(code) && code >= 100 && code <= 599)
  return [...new Set(validCodes)].sort((a, b) => a - b)
}

export function readPoolModeRetryStatusCodes(value: unknown): { input: string; disabled: boolean } {
  if (!Array.isArray(value)) return { input: '', disabled: false }

  const codes = normalizeStatusCodes(value.map((code: unknown) => {
    if (typeof code === 'number') return Math.trunc(code)
    if (typeof code === 'string' && /^[+-]?\d+$/.test(code.trim())) return Number(code)
    return NaN
  }))
  return { input: codes.join(', '), disabled: codes.length === 0 }
}

export function applyPoolModeRetryStatusCodes(
  credentials: Record<string, unknown>,
  field: { input: string; disabled: boolean }
) {
  const codes = normalizeStatusCodes(field.input.split(/[,\s]+/).map(Number))
  if (field.disabled) {
    credentials.pool_mode_retry_status_codes = []
  } else if (codes.length > 0) {
    credentials.pool_mode_retry_status_codes = codes
  } else {
    delete credentials.pool_mode_retry_status_codes
  }
}

export function applyCustomErrorCodes(
  credentials: Record<string, unknown>,
  enabled: boolean,
  useSystemDefault: boolean,
  codes: number[]
) {
  delete credentials.custom_error_codes_enabled
  delete credentials.custom_error_codes_use_system_default
  delete credentials.custom_error_codes

  if (!enabled) return
  if (useSystemDefault) {
    // Older versions treat an enabled policy without a list as matching every code.
    credentials.custom_error_codes_use_system_default = true
  } else {
    credentials.custom_error_codes_enabled = true
    credentials.custom_error_codes = [...codes]
  }
}
