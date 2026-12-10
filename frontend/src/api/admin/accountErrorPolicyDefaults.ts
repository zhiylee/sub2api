import { apiClient } from '../client'

export interface AccountErrorPolicyDefaults {
  pool_mode_retry_status_codes: number[]
  custom_error_codes: number[]
}

const endpoint = '/admin/settings/account-error-policy-defaults'

export async function getAccountErrorPolicyDefaults(): Promise<AccountErrorPolicyDefaults> {
  const { data } = await apiClient.get<AccountErrorPolicyDefaults>(endpoint)
  return data
}

export async function updateAccountErrorPolicyDefaults(
  settings: AccountErrorPolicyDefaults
): Promise<AccountErrorPolicyDefaults> {
  const { data } = await apiClient.put<AccountErrorPolicyDefaults>(endpoint, settings)
  return data
}
