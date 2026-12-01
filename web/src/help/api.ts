import type { Client } from '../api'

export interface HelpArticleMeta {
  audience: 'user' | 'admin'
  slug: string
  title: string
  summary: string
  icon: string
  order: number
  keywords?: string[]
  screen?: string
  tour?: string
}

export interface HelpArticle {
  article: HelpArticleMeta
  body: string
  related: { audience: 'user' | 'admin'; slug: string; title: string }[]
}

export interface HelpResult {
  audience: 'user' | 'admin'
  slug: string
  title: string
  summary: string
  icon: string
  snippet: string
}

export const helpApi = (client: Client) => ({
  index: () => client.request<{ articles: HelpArticleMeta[]; admin: boolean }>('GET', '/api/v1/help', undefined, { reauth: false }),
  search: (q: string) => client.request<{ results: HelpResult[] }>('GET', `/api/v1/help/search?q=${encodeURIComponent(q)}`, undefined, { reauth: false }),
  article: (id: string) => {
    const [aud, slug] = id.split('/')
    return client.request<HelpArticle>('GET', `/api/v1/help/${aud}/articles/${encodeURIComponent(slug)}`, undefined, { reauth: false })
  },
})

/** Resolves an article image reference to its protected route, or null. */
export function helpImageUrl(audience: string, src: string): string | null {
  const m = /^images\/([a-z0-9]+(?:-[a-z0-9]+)*\.png)$/.exec(src)
  return m ? `/api/v1/help/${audience}/images/${m[1]}` : null
}

export const isGuideId = (v: string | null): v is string => !!v && /^(user|admin)\/[a-z0-9]+(?:-[a-z0-9]+)*$/.test(v)
