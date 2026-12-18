import type { OpenAIEndpointCapability } from '@/types'

const endpointCapabilities = ['chat_completions', 'embeddings', 'seedance'] as const
const defaultEndpointCapabilities: OpenAIEndpointCapability[] = ['chat_completions', 'embeddings']

export function readOpenAIEndpointCapabilities(credentials?: Record<string, unknown>): OpenAIEndpointCapability[] {
  const raw = credentials?.openai_capabilities
  if (Array.isArray(raw) && raw.length > 0) {
    return endpointCapabilities.filter((capability) => raw.includes(capability))
  }
  if (raw && typeof raw === 'object' && Object.keys(raw).length > 0) {
    const capabilityMap = raw as Record<string, unknown>
    return endpointCapabilities.filter((capability) => capabilityMap[capability] === true)
  }
  return [...defaultEndpointCapabilities]
}

export function openAIEndpointCapabilitiesPayload(capabilities: OpenAIEndpointCapability[]) {
  const selected = endpointCapabilities.filter((capability) => capabilities.includes(capability))
  if (selected.length === 0) {
    // An empty array means use the defaults. An account can explicitly accept only Alpha Search.
    return { chat_completions: false, embeddings: false, seedance: false }
  }
  if (selected.length === 2 && selected.includes('chat_completions') && selected.includes('embeddings')) {
    return null
  }
  return selected
}

export function applyOpenAIEndpointCapabilities(
  credentials: Record<string, unknown>,
  capabilities: OpenAIEndpointCapability[]
) {
  const payload = openAIEndpointCapabilitiesPayload(capabilities)
  if (payload === null) {
    delete credentials.openai_capabilities
  } else {
    credentials.openai_capabilities = payload
  }
}
