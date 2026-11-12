import { apiBaseUrl, apiRequest, ApiError } from "./client"

export type BookMetric = {
  value: number
  metric: string
}

export type BookRating = {
  value: number
  scale: number
  count?: number
}

export type BookSource = {
  provider: string
  id?: string
  url?: string
  popularity?: BookMetric
  rating?: BookRating
}

export type AccessOption = {
  provider: string
  format: string
  url: string
  title?: string
  authors?: string[]
  year?: number
  language?: string
  size_bytes?: number
  isbns?: string[]
  match_type?: string
  rights_status?: string
}

export type Book = {
  id?: string
  title: string
  authors?: string[]
  description?: string
  year?: number
  year_kind?: string
  genres?: string[]
  subjects?: string[]
  languages?: string[]
  isbns?: string[]
  url?: string
  cover_url?: string
  license?: string
  access_urls?: string[]
  access_options?: AccessOption[]
  popularity?: BookMetric
  rating?: BookRating
  source: BookSource
}

export type SearchResult = {
  book: Book
  sources: BookSource[]
  rrf_score: number
}

export type ProviderStatus = {
  provider: string
  status: "ok" | "partial" | "skipped" | "error"
  reason?: string
  count?: number
}

export type SearchResponse = {
  results: SearchResult[]
  providers: ProviderStatus[]
  limit: number
  page?: number
  has_more?: boolean
}

export type BookSearchParams = {
  topics: string[]
  genre?: string
  providers?: string[]
  minYear?: number
  maxYear?: number
  language?: string
  minRating?: number
  limit?: number
  page?: number
}

export type AccessOptionsRequest = {
  title: string
  authors?: string[]
  isbns?: string[]
}

export type AccessOptionsResponse = {
  options: AccessOption[]
}

export type SearchProgressOptions = {
  signal?: AbortSignal
  onUpdate: (response: SearchResponse) => void
}

export function findBookAccessOptions(request: AccessOptionsRequest, options?: { signal?: AbortSignal }) {
  return apiRequest<AccessOptionsResponse>("/books/access-options", {
    method: "POST",
    body: JSON.stringify(request),
    signal: options?.signal,
  })
}

export function searchBooks(params: BookSearchParams, options?: { signal?: AbortSignal }) {
  return apiRequest<SearchResponse>(`/books/search?${buildSearchQuery(params).toString()}`, {
    signal: options?.signal,
  })
}

export async function searchBooksProgressively(params: BookSearchParams, options: SearchProgressOptions) {
  const response = await fetch(`${apiBaseUrl}/books/search/stream?${buildSearchQuery(params).toString()}`, {
    headers: { Accept: "text/event-stream" },
    signal: options.signal,
  })
  if (!response.ok) {
    const body = await response.json().catch(() => null) as { error?: string } | null
    throw new ApiError(body?.error || `Request failed with status ${response.status}`, response.status)
  }
  if (!response.body) throw new Error("The search stream is unavailable")

  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ""
  let complete: SearchResponse | undefined
  try {
    while (true) {
      const { value, done } = await reader.read()
      buffer += decoder.decode(value, { stream: !done })
      let separator = /\r?\n\r?\n/.exec(buffer)
      while (separator) {
        const block = buffer.slice(0, separator.index)
        buffer = buffer.slice(separator.index + separator[0].length)
        const parsed = parseSearchEvent(block)
        if (parsed?.type === "update") options.onUpdate(parsed.response)
        if (parsed?.type === "complete") {
          complete = parsed.response
          options.onUpdate(parsed.response)
        }
        if (parsed?.type === "failure") {
          throw new Error(parsed.error)
        }
        separator = /\r?\n\r?\n/.exec(buffer)
      }
      if (done) break
    }
  } finally {
    reader.releaseLock()
  }
  if (!complete) throw new Error("The search stream ended before it completed")
  return complete
}

function parseSearchEvent(block: string):
  | { type: "update" | "complete"; response: SearchResponse }
  | { type: "failure"; error: string }
  | undefined {
  let event = "message"
  const data: string[] = []
  for (const line of block.split(/\r?\n/)) {
    if (line.startsWith("event:")) event = line.slice(6).trim()
    else if (line.startsWith("data:")) data.push(line.slice(5).trimStart())
  }
  if (data.length === 0) return undefined
  const value = JSON.parse(data.join("\n")) as SearchResponse | { error?: string }
  if (event === "failure") {
    return { type: "failure", error: "error" in value && value.error ? value.error : "All book catalogs failed" }
  }
  if (event === "update" || event === "complete") {
    return { type: event, response: value as SearchResponse }
  }
  return undefined
}

function buildSearchQuery(params: BookSearchParams) {
  const query = new URLSearchParams()
  for (const topic of params.topics) {
    query.append("topic", topic)
  }
  for (const provider of params.providers ?? []) {
    query.append("provider", provider)
  }
  if (params.genre) query.set("genre", params.genre)
  if (params.minYear !== undefined) query.set("min_year", String(params.minYear))
  if (params.maxYear !== undefined) query.set("max_year", String(params.maxYear))
  if (params.language) query.set("language", params.language)
  if (params.minRating !== undefined) query.set("min_rating", String(params.minRating))
  if (params.limit !== undefined) query.set("limit", String(params.limit))
  if (params.page !== undefined && params.page > 1) query.set("page", String(params.page))
  return query
}
