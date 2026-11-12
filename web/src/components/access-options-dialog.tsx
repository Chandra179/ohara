import { useEffect, useMemo, useState } from "react"

import { findBookAccessOptions, type AccessOption, type Book } from "@/api/books"
import { sendAccessClick } from "@/api/events"
import { Button } from "@/components/ui/button"

type FormatFilter = "all" | "pdf" | "epub"

function safeOption(option: AccessOption): boolean {
  if (option.format !== "pdf" && option.format !== "epub") return false
  try {
    const url = new URL(option.url)
    if (url.protocol !== "https:" || url.username || url.password || url.port || url.hash) return false
    if (option.provider === "libgen") {
      const queryKeys = [...url.searchParams.keys()]
      return ["libgen.li", "libgen.vg", "libgen.la", "libgen.bz", "libgen.gl"].includes(url.hostname)
        && url.pathname === "/ads.php"
        && queryKeys.length === 1 && queryKeys[0] === "md5"
        && /^[a-f0-9]{32}$/i.test(url.searchParams.get("md5") ?? "")
    }
    return option.provider === "gutendex" && url.hostname === "www.gutenberg.org"
  } catch {
    return false
  }
}

function optionKey(option: AccessOption) {
  return `${option.provider}|${option.format}|${option.url}`.toLowerCase()
}

function formatSize(bytes?: number) {
  if (!bytes || bytes < 0) return undefined
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function sourceName(provider: string) {
  if (provider === "libgen") return "Library Genesis"
  if (provider === "gutendex") return "Project Gutenberg"
  return provider
}

export function AccessOptionsDialog({
  book,
  open,
  onOpenChange,
}: {
  book: Book
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const [remoteOptions, setRemoteOptions] = useState<AccessOption[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(false)
  const [filter, setFilter] = useState<FormatFilter>("all")
  const [selectedKey, setSelectedKey] = useState<string | null>(null)

  useEffect(() => {
    if (!open) return
    const controller = new AbortController()
    setRemoteOptions([])
    setError(false)
    setLoading(true)
    setFilter("all")
    setSelectedKey(null)
    void findBookAccessOptions({
      title: book.title,
      authors: book.authors ?? [],
      isbns: book.isbns ?? [],
    }, { signal: controller.signal }).then((response) => {
      setRemoteOptions(response.options ?? [])
    }).catch(() => {
      if (!controller.signal.aborted) setError(true)
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false)
    })
    return () => controller.abort()
  }, [book.authors, book.isbns, book.title, open])

  const options = useMemo(() => {
    const unique = new Map<string, AccessOption>()
    for (const option of [...(book.access_options ?? []), ...remoteOptions]) {
      if (safeOption(option)) unique.set(optionKey(option), option)
    }
    return [...unique.values()]
  }, [book.access_options, remoteOptions])
  const visibleOptions = options.filter((option) => filter === "all" || option.format === filter)
  const selectedOption = visibleOptions.find((option) => optionKey(option) === selectedKey)

  useEffect(() => {
    if (!open || loading) return
    const exactMatches = options.filter((option) => option.provider === "libgen" && option.match_type === "isbn")
    if (exactMatches.length === 1) setSelectedKey(optionKey(exactMatches[0]))
  }, [loading, open, options])

  if (!open) return null

  function chooseFilter(nextFilter: FormatFilter) {
    setFilter(nextFilter)
    if (selectedKey) {
      const selected = options.find((option) => optionKey(option) === selectedKey)
      if (selected && nextFilter !== "all" && selected.format !== nextFilter) setSelectedKey(null)
    }
  }

  function openSelectedSource() {
    if (!selectedOption) return
    window.open(selectedOption.url, "_blank", "noopener,noreferrer")
    sendAccessClick(selectedOption.provider)
    onOpenChange(false)
  }

  const hasLibgen = visibleOptions.some((option) => option.provider === "libgen")

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4"
      onMouseDown={(event) => { if (event.target === event.currentTarget) onOpenChange(false) }}
    >
      <section
        aria-labelledby="access-options-title"
        aria-modal="true"
        className="max-h-[min(88vh,760px)] w-full max-w-2xl overflow-hidden rounded-xl border border-border bg-card text-card-foreground shadow-2xl"
        role="dialog"
      >
        <header className="flex items-start justify-between gap-4 border-b border-border px-5 py-4 sm:px-6">
          <div className="min-w-0">
            <p className="font-sans text-[11px] font-semibold uppercase tracking-[0.15em] text-muted-foreground">Available formats</p>
            <h2 id="access-options-title" className="mt-1 font-serif text-xl leading-tight">{book.title}</h2>
            <p className="mt-1 font-sans text-sm text-muted-foreground">Choose a PDF or EPUB copy to open at its source.</p>
          </div>
          <button
            aria-label="Close format chooser"
            className="rounded-md px-2 py-1 font-sans text-xl leading-none text-muted-foreground hover:bg-secondary"
            onClick={() => onOpenChange(false)}
            type="button"
          >×</button>
        </header>

        <div className="max-h-[calc(min(88vh,760px)-150px)] overflow-y-auto px-5 py-4 sm:px-6">
          {hasLibgen && (
            <aside className="mb-4 rounded-md border border-amber-300 bg-amber-50 px-3.5 py-3 font-sans text-sm text-amber-950" role="note">
              <strong className="block">Rights are unverified for Library Genesis copies.</strong>
              <span>Check that you are allowed to access the selected copy before opening its source page.</span>
            </aside>
          )}

          <div aria-label="Filter by format" className="mb-4 flex gap-2" role="group">
            {(["all", "epub", "pdf"] as const).map((format) => (
              <button
                aria-pressed={filter === format}
                className={`rounded-full border px-3.5 py-1.5 font-sans text-xs font-semibold uppercase tracking-wide transition-colors ${filter === format ? "border-primary bg-primary text-primary-foreground" : "border-border bg-background text-muted-foreground hover:bg-secondary"}`}
                key={format}
                onClick={() => chooseFilter(format)}
                type="button"
              >
                {format === "all" ? `All (${options.length})` : `${format.toUpperCase()} (${options.filter((option) => option.format === format).length})`}
              </button>
            ))}
          </div>

          {loading && <p className="mb-3 font-sans text-sm text-muted-foreground" role="status">Checking for available copies…</p>}
          {error && (
            <p className="mb-3 rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 font-sans text-sm text-destructive" role="alert">
              Could not check for additional copies. You can still choose a format already listed here.
            </p>
          )}

          {visibleOptions.length > 0 ? (
            <fieldset className="space-y-2 border-0 p-0">
              <legend className="sr-only">Choose a copy</legend>
              {visibleOptions.map((option) => {
                const key = optionKey(option)
                const size = formatSize(option.size_bytes)
                return (
                  <label
                    className={`flex cursor-pointer gap-3 rounded-lg border p-3.5 transition-colors ${selectedKey === key ? "border-primary bg-primary/5 ring-1 ring-primary/25" : "border-border bg-background hover:bg-secondary/60"}`}
                    key={key}
                  >
                    <input
                      aria-label={`${option.format.toUpperCase()} from ${sourceName(option.provider)}${option.title ? `, ${option.title}` : ""}`}
                      checked={selectedKey === key}
                      className="mt-1 accent-primary"
                      name="access-option"
                      onChange={() => setSelectedKey(key)}
                      type="radio"
                    />
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-center gap-2">
                        <strong className="font-sans text-sm uppercase tracking-wide">{option.format.toUpperCase()}</strong>
                        <span className="font-sans text-xs text-muted-foreground">{sourceName(option.provider)}</span>
                        {option.provider === "libgen" ? (
                          <span className="rounded-full border border-amber-400 bg-amber-100 px-2 py-0.5 font-sans text-[10px] font-bold uppercase tracking-wide text-amber-900">Unverified rights</span>
                        ) : (
                          <span className="rounded-full border border-emerald-300 bg-emerald-50 px-2 py-0.5 font-sans text-[10px] font-bold uppercase tracking-wide text-emerald-900">Public domain</span>
                        )}
                      </span>
                      <span className="mt-1 block truncate font-serif text-base">{option.title || book.title}</span>
                      <span className="mt-0.5 block font-sans text-xs text-muted-foreground">
                        {[option.authors?.join(", "), option.year, option.language, size].filter(Boolean).join(" · ") || "Edition details unavailable"}
                      </span>
                    </span>
                  </label>
                )
              })}
            </fieldset>
          ) : loading && options.length === 0 ? (
            <div aria-hidden="true" className="space-y-2">
              <div className="h-[82px] animate-pulse rounded-lg bg-secondary" />
              <div className="h-[82px] animate-pulse rounded-lg bg-secondary" />
            </div>
          ) : !loading && !error ? (
            <div className="rounded-lg border border-dashed border-border px-4 py-8 text-center">
              <p className="font-serif text-lg">No {filter === "all" ? "PDF or EPUB" : filter.toUpperCase()} copies found</p>
              <p className="mt-1 font-sans text-sm text-muted-foreground">Try another edition or check back later.</p>
            </div>
          ) : null}
        </div>

        <footer className="flex items-center justify-between gap-3 border-t border-border bg-secondary/40 px-5 py-4 sm:px-6">
          <p className="font-sans text-xs text-muted-foreground">The file opens from the selected source.</p>
          <div className="flex gap-2">
            <Button onClick={() => onOpenChange(false)} type="button" variant="outline">Cancel</Button>
            <Button disabled={!selectedOption} onClick={openSelectedSource} type="button">Open selected source</Button>
          </div>
        </footer>
      </section>
    </div>
  )
}
