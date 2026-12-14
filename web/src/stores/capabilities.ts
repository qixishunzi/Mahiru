import { defineStore } from 'pinia'
import { ref } from 'vue'
import { adminApi } from '@/api'
import type { ClientCapability, ProtocolRegistry } from '@/api/types'

/** Capability registry (drives the inbound wizard) and the client matrix. */
export const useCapabilityStore = defineStore('capabilities', () => {
  const protocols = ref<ProtocolRegistry | null>(null)
  const clients = ref<ClientCapability[] | null>(null)

  async function loadProtocols(force = false): Promise<ProtocolRegistry> {
    if (protocols.value && !force) return protocols.value
    protocols.value = await adminApi.get<ProtocolRegistry>('/capabilities/protocols')
    return protocols.value
  }

  async function loadClients(force = false): Promise<ClientCapability[]> {
    if (clients.value && !force) return clients.value
    clients.value = (await adminApi.get<ClientCapability[] | null>('/capabilities/clients')) ?? []
    return clients.value
  }

  function reset() {
    protocols.value = null
    clients.value = null
  }

  return { protocols, clients, loadProtocols, loadClients, reset }
})
