import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { Icon } from "@/components/Icon";
import { exampleYaml, type ApplicationExample } from "./examples";

export function ApplicationFile({ app }: { app: ApplicationExample }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const code = useRef<HTMLElement>(null);
  const [feedback, setFeedback] = useState("Copy");
  const yaml = exampleYaml(app);

  useEffect(() => {
    if (feedback === "Copy") return;
    const timeout = window.setTimeout(() => setFeedback("Copy"), 2000);
    return () => window.clearTimeout(timeout);
  }, [feedback]);

  async function copyFile() {
    try {
      await navigator.clipboard.writeText(yaml);
      setFeedback("Copied");
    } catch {
      // Keep the example useful on sites where clipboard access is disabled.
      if (code.current) window.getSelection()?.selectAllChildren(code.current);
      setFeedback("Select & copy");
    }
  }

  return (
    <>
      <button
        id="inspectFile"
        aria-haspopup="dialog"
        onClick={() => dialog.current?.showModal()}
      >
        View Git file
      </button>
      <dialog
        ref={dialog}
        id="file"
        aria-labelledby="filename"
        onClose={() => setFeedback("Copy")}
      >
        <form className="spread micro" method="dialog">
          <span id="filename">{app.name}.yaml</span>
          <button aria-label="Close" className="round">
            <Icon name="close" />
          </button>
        </form>
        <pre>
          <code ref={code}>
            {yaml
              .split(/(^ *[a-zA-Z]+:)/m)
              .map((part, i) =>
                i % 2 === 1 ? <b key={part}>{part}</b> : part,
              )}
          </code>
        </pre>
        <div className="spread">
          <button className="btn sm" onClick={copyFile}>
            <Icon name="i-copy" />
            <span role="status">{feedback}</span>
          </button>
          <Link
            prefetch={false}
            className="more"
            href="/docs/resources/chomage.dev/cluster"
          >
            Running services <Icon name="out" />
          </Link>
        </div>
      </dialog>
    </>
  );
}
