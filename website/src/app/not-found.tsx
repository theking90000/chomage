import type { Metadata } from "next";
import Link from "next/link";
import { Icon } from "@/components/Icon";
import styles from "./not-found.module.css";

export const metadata: Metadata = {
  title: "Page not found — Chomage",
};

export default function NotFound() {
  return (
    <main className={styles.missing}>
      <div className="kicker">
        <Icon name="mark" />
        Chomage / 404
      </div>
      <h1>
        Page <span>not found.</span>
      </h1>
      <div className={styles.number} aria-hidden="true">
        4<i className="model desktop" />4
      </div>
      <Link href="/" className="btn">
        Back to Chomage <Icon name="arr" />
      </Link>
    </main>
  );
}
