import { readFileSync } from 'fs'

export function load(path: string) {
  return parse(readFileSync(path, 'utf8'))
}

function parse(text: string) {
  return text.trim()
}
