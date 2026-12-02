// Recreates dist/.keep after `vite build` empties the output directory so that
// the Go `//go:embed all:dist` directive keeps compiling on clean checkouts.
import { mkdirSync, writeFileSync, existsSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const dist = join(dirname(fileURLToPath(import.meta.url)), '..', 'dist')
mkdirSync(dist, { recursive: true })
const keep = join(dist, '.keep')
if (!existsSync(keep)) writeFileSync(keep, '')
