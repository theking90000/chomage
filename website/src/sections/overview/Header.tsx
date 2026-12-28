"use client";

import { usePathname } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { Icon } from "@/components/Icon";
import { repository } from "@/lib/links";
import { Brand } from "./Brand";

const navigation = [
  { href: "/", label: "Overview" },
  { href: "/principles", label: "Principles" },
  { href: "/architecture", label: "Architecture" },
  { href: "/packages", label: "Packages" },
  { href: "/docs", label: "Docs" },
];

export function Header() {
  const path = usePathname();
  const [open, setOpen] = useState(false);
  const links = useRef<HTMLElement>(null);
  const menu = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;

    links.current?.querySelector("a")?.focus({ preventScroll: true });

    function dismiss(event: Event) {
      if (
        event.target instanceof Node &&
        !links.current?.contains(event.target) &&
        !menu.current?.contains(event.target)
      ) {
        setOpen(false);
      }
    }

    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        setOpen(false);
        menu.current?.focus();
      }
    }

    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("focusin", dismiss);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("focusin", dismiss);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  return (
    <header className="site-header wrap spread">
      <a className="btn skip-link" href="#main">
        Skip to content
      </a>
      <Brand href="/" />
      <nav
        id="links"
        ref={links}
        aria-label="Main"
        className={open ? "row open" : "row"}
      >
        {navigation.map(({ href, label }) => (
          <a
            key={href}
            href={href}
            aria-current={path === href ? "page" : undefined}
            onClick={() => setOpen(false)}
          >
            {label}
          </a>
        ))}
      </nav>
      <div className="row">
        <a className="btn" href={repository}>
          <Icon name="git" />
          GitHub
          <Icon name="out" className="i out" />
        </a>
        <button
          id="menu"
          type="button"
          ref={menu}
          aria-label="Navigation"
          aria-expanded={open}
          aria-controls="links"
          onClick={() => setOpen(!open)}
        >
          {open ? (
            <Icon name="close" />
          ) : (
            <svg aria-hidden="true" className="i" viewBox="0 0 24 24">
              <path d="M3 8h18M3 16h18" />
            </svg>
          )}
        </button>
      </div>
    </header>
  );
}
