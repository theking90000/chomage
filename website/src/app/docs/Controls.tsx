"use client";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useStaticSearch } from "fumadocs-core/search/client/orama-static";

export function Search() {
  const dialog = useRef<HTMLDialogElement>(null);
  const { search, onSearchChange, data, error, isLoading } = useStaticSearch({
    from: "/docs/search.json",
  });
  useEffect(() => {
    function shortcut(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        dialog.current?.showModal();
      }
    }
    document.addEventListener("keydown", shortcut);
    return () => document.removeEventListener("keydown", shortcut);
  }, []);
  return (
    <>
      <button
        className="search-trigger"
        onClick={() => dialog.current?.showModal()}
      >
        Search docs <kbd>⌘ K</kbd>
      </button>
      <dialog ref={dialog} aria-label="Search documentation">
        <form method="dialog" className="row">
          <input
            autoFocus
            aria-label="Search docs"
            type="search"
            placeholder="Search documentation…"
            value={search}
            onChange={(e) => onSearchChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                if (!isLoading && data?.query === search)
                  dialog.current?.querySelector("a")?.click();
              }
            }}
          />
          <button>Close</button>
        </form>
        <div role="status">
          {error
            ? "Search unavailable"
            : isLoading
              ? "Searching…"
              : data?.items.length === 0
                ? "No results"
                : null}
        </div>
        {data?.items.map(
          (item) =>
            item.type === "page" && (
              <a
                key={item.id}
                href={item.url}
                onClick={() => dialog.current?.close()}
              >
                {item.content}
                <small>{item.breadcrumbs}</small>
              </a>
            ),
        )}
      </dialog>
    </>
  );
}

export function CodeBlock({ children }: { children: ReactNode }) {
  const block = useRef<HTMLDivElement>(null);
  const [message, setMessage] = useState("Copy");
  async function copy() {
    try {
      await navigator.clipboard.writeText(
        block.current!.querySelector("code")!.textContent,
      );
      setMessage("Copied");
    } catch {
      setMessage("Copy failed");
    }
    setTimeout(() => setMessage("Copy"), 1800);
  }
  return (
    <div className="code-block" ref={block}>
      <button onClick={copy} aria-live="polite">
        {message}
      </button>
      {children}
    </div>
  );
}
