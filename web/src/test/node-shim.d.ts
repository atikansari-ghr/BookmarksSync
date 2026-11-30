// Minimal Node typings for tests that read source files (vitest runs on Node).
declare module 'node:fs' {
  export function readFileSync(path: string, encoding: 'utf8'): string
}
declare const process: { cwd(): string }
