import { formatDateLocalInput } from '@/utils/format'

export function getDefaultUsageDateRange(): { start: string; end: string } {
  const today = formatDateLocalInput(new Date())
  return { start: today, end: today }
}
