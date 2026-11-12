import { afterEach, expect, it, vi } from "vitest"

import { findBookAccessOptions, searchBooks } from "@/api/books"
import { ApiError } from "@/api/client"

afterEach(() => vi.unstubAllGlobals())

it("sends the applied search, filters, and pagination through the API client", async () => {
  const response = { results: [], providers: [], limit: 24, page: 2, has_more: false }
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify(response)))
  vi.stubGlobal("fetch", fetch)
  const controller = new AbortController()
  const result = await searchBooks({
    topics: ["biology", "ecology"], genre: "science", providers: ["gutendex"],
    language: "en", minYear: 1900, maxYear: 1999, minRating: 4, limit: 24, page: 2,
  }, { signal: controller.signal })
  const [requestUrl, options] = fetch.mock.calls[0]
  const query = new URL(requestUrl, "https://trafae.test").searchParams
  expect(query.getAll("topic")).toEqual(["biology", "ecology"])
  expect(Object.fromEntries(query)).toMatchObject({
    genre: "science", provider: "gutendex", language: "en",
    min_year: "1900", max_year: "1999", min_rating: "4", limit: "24", page: "2",
  })
  expect(options.signal).toBe(controller.signal)
  expect(result).toEqual(response)
})

it("surfaces the API's total provider failure instead of treating it as empty results", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(
    JSON.stringify({ error: "all eligible book providers failed" }), { status: 503 },
  )))
  await expect(searchBooks({ topics: ["biology"] })).rejects.toMatchObject({
    name: "ApiError", status: 503, message: "all eligible book providers failed",
  } satisfies Partial<ApiError>)
})

it("requests access options on demand with the selected book metadata", async () => {
  const response = { options: [] }
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify(response)))
  vi.stubGlobal("fetch", fetch)
  const controller = new AbortController()
  const result = await findBookAccessOptions({
    title: "Biology", authors: ["Ada Author"], isbns: ["9780123456789"],
  }, { signal: controller.signal })
  const [requestUrl, options] = fetch.mock.calls[0]
  expect(requestUrl).toBe("/api/books/access-options")
  expect(options.method).toBe("POST")
  expect(JSON.parse(options.body)).toEqual({
    title: "Biology", authors: ["Ada Author"], isbns: ["9780123456789"],
  })
  expect(options.signal).toBe(controller.signal)
  expect(result).toEqual(response)
})
