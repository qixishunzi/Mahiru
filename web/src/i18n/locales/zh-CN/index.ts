import { deepMerge, type MessageTree } from '../../index'

const mods = import.meta.glob<{ default: MessageTree }>(['./*.ts', '!./index.ts'], { eager: true })

const messages: MessageTree = {}
for (const key of Object.keys(mods).sort()) {
  deepMerge(messages, mods[key]!.default)
}

export default messages
