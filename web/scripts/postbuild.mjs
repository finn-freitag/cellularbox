import { cpSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const src = resolve(__dirname, '../dist')
const dst = resolve(__dirname, '../../internal/webui/dist')

rmSync(dst, { recursive: true, force: true })
mkdirSync(dst, { recursive: true })
cpSync(src, dst, { recursive: true })
writeFileSync(resolve(dst, '.gitkeep'), '')
console.log('Copied web/dist -> internal/webui/dist')
