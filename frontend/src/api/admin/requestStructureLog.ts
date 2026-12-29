import { apiClient } from '../client'

export type RequestStructureLogScope = 'all' | 'selected_groups'

export interface RequestStructureLogSettings {
  enabled: boolean
  scope: RequestStructureLogScope
  group_ids: number[]
  capture_instructions: boolean
  instruction_scope: RequestStructureLogScope
  instruction_group_ids: number[]
}

export interface RequestStructureLogStatus {
  configured: boolean
  active: boolean
  queue_depth: number
  dropped: number
  last_success_at: string | null
  last_refresh_at: string | null
  revision: number
}

interface RequestStructureLog {
  settings: RequestStructureLogSettings
  status: RequestStructureLogStatus
}

const endpoint = '/admin/settings/request-structure-log'

export async function getRequestStructureLog() {
  const { data } = await apiClient.get<RequestStructureLog>(endpoint)
  return data
}

export async function updateRequestStructureLog(settings: RequestStructureLogSettings) {
  const { data } = await apiClient.put<RequestStructureLog>(endpoint, settings)
  return data
}

export async function testRequestStructureLog() {
  const { data } = await apiClient.post<{ trace_id: string; status: RequestStructureLogStatus }>(endpoint + '/test')
  return data
}
