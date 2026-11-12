import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import type { AccessOption, Book, SearchResult } from "@/api/books"
import { findBookAccessOptions } from "@/api/books"
import { sendAccessClick } from "@/api/events"
import { BookCard } from "@/components/book-card"

vi.mock("@/api/events", () => ({ sendAccessClick: vi.fn() }))
vi.mock("@/api/books", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/books")>()
  return { ...actual, findBookAccessOptions: vi.fn() }
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

beforeEach(() => {
  vi.mocked(findBookAccessOptions).mockReset().mockResolvedValue({ options: [] })
  vi.mocked(sendAccessClick).mockClear()
})

function result(overrides: Partial<Book> = {}): SearchResult {
  return {
    book: {
      title: "Biology",
      authors: ["Ada Author"],
      isbns: ["9780123456789"],
      url: "https://catalog.test/book",
      source: { provider: "open_library" },
      ...overrides,
    },
    sources: [{ provider: "open_library" }, { provider: "gutendex" }],
    rrf_score: 0.03,
  }
}

function option(overrides: Partial<AccessOption> = {}): AccessOption {
  return {
    provider: "libgen",
    format: "pdf",
    url: "https://libgen.li/ads.php?md5=0123456789abcdef0123456789abcdef",
    title: "Biology",
    authors: ["Ada Author"],
    year: 2022,
    language: "English",
    size_bytes: 2_621_440,
    match_type: "title_author",
    rights_status: "unverified",
    ...overrides,
  }
}

function openChooser(overrides: Partial<Book> = {}) {
  render(<BookCard result={result(overrides)} />)
  fireEvent.click(screen.getByRole("button", { name: "Choose PDF or EPUB" }))
}

it("opens the chooser on demand and shows its loading state", async () => {
  let resolve: (value: { options: AccessOption[] }) => void = () => undefined
  vi.mocked(findBookAccessOptions).mockReturnValue(new Promise((done) => { resolve = done }))
  render(<BookCard result={result()} />)

  expect(findBookAccessOptions).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole("button", { name: "Choose PDF or EPUB" }))
  expect(screen.getByRole("status").textContent).toContain("Checking for available copies")
  expect(findBookAccessOptions).toHaveBeenCalledWith({
    title: "Biology", authors: ["Ada Author"], isbns: ["9780123456789"],
  }, expect.objectContaining({ signal: expect.any(AbortSignal) }))
  resolve({ options: [] })
  await screen.findByText("No PDF or EPUB copies found")
})

it("filters to PDF or EPUB and never displays other file formats", async () => {
  vi.mocked(findBookAccessOptions).mockResolvedValue({ options: [
    option({ format: "pdf" }),
    option({ format: "epub", url: "https://libgen.li/ads.php?md5=1123456789abcdef0123456789abcdef" }),
    option({ format: "mobi", url: "https://libgen.li/ads.php?md5=2123456789abcdef0123456789abcdef" }),
  ] })
  openChooser()
  await screen.findByText("EPUB", { selector: "strong" })
  expect(screen.getByText("PDF", { selector: "strong" })).toBeTruthy()
  expect(screen.queryByText("MOBI")).toBeNull()

  fireEvent.click(screen.getByRole("button", { name: "PDF (1)" }))
  expect(screen.getByText("PDF", { selector: "strong" })).toBeTruthy()
  expect(screen.queryByText("EPUB", { selector: "strong" })).toBeNull()
})

it("shows empty-result and lookup-error states", async () => {
  openChooser()
  expect(await screen.findByText("No PDF or EPUB copies found")).toBeTruthy()
  cleanup()

  vi.mocked(findBookAccessOptions).mockRejectedValueOnce(new Error("network unavailable"))
  openChooser()
  expect(await screen.findByRole("alert")).toBeTruthy()
  expect(screen.getByText("Could not check for additional copies. You can still choose a format already listed here.")).toBeTruthy()
})

it("preselects one exact ISBN result", async () => {
  vi.mocked(findBookAccessOptions).mockResolvedValue({ options: [option({ match_type: "isbn" })] })
  openChooser()
  const open = await screen.findByRole("button", { name: "Open selected source" })
  await waitFor(() => expect(open.hasAttribute("disabled")).toBe(false))
  expect((screen.getByRole("radio") as HTMLInputElement).checked).toBe(true)
})

it("requires manual selection when exact matches are ambiguous", async () => {
  vi.mocked(findBookAccessOptions).mockResolvedValue({ options: [
    option({ url: "https://libgen.li/ads.php?md5=0123456789abcdef0123456789abcdef", format: "pdf", match_type: "isbn" }),
    option({ url: "https://libgen.li/ads.php?md5=1123456789abcdef0123456789abcdef", format: "epub", match_type: "isbn" }),
  ] })
  openChooser()
  const open = await screen.findByRole("button", { name: "Open selected source" })
  expect(open.hasAttribute("disabled")).toBe(true)
  const radios = screen.getAllByRole("radio") as HTMLInputElement[]
  expect(radios.every((radio) => !radio.checked)).toBe(true)
  fireEvent.click(radios[1])
  expect(open.hasAttribute("disabled")).toBe(false)
})

it("shows rights warning before opening a selected LibGen source and records the click", async () => {
  const libgenOption = option()
  vi.mocked(findBookAccessOptions).mockResolvedValue({ options: [libgenOption] })
  const openWindow = vi.spyOn(window, "open").mockReturnValue(null)
  openChooser()

  expect(await screen.findByText("Rights are unverified for Library Genesis copies.")).toBeTruthy()
  expect(screen.getByText("Unverified rights")).toBeTruthy()
  fireEvent.click(screen.getByRole("radio"))
  fireEvent.click(screen.getByRole("button", { name: "Open selected source" }))

  expect(openWindow).toHaveBeenCalledExactlyOnceWith(libgenOption.url, "_blank", "noopener,noreferrer")
  expect(sendAccessClick).toHaveBeenCalledExactlyOnceWith("libgen")
  expect(screen.queryByRole("dialog")).toBeNull()
})

it("uses a compact top-right icon action and removes the source link", () => {
  render(<BookCard result={result()} />)
  const download = screen.getByRole("button", { name: "Choose PDF or EPUB" })
  expect(download.closest('[data-slot="card-header"]')).not.toBeNull()
  expect(screen.queryByRole("link", { name: "View source" })).toBeNull()
  expect(screen.queryByText("Choose PDF / EPUB")).toBeNull()
  expect(screen.queryByRole("dialog")).toBeNull()
})
