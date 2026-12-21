"use client";
import { Fragment, useRef, useState } from "react";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import { repository } from "@/lib/links";
import "./servers.css";

const machines = [
  { model: "desktop", label: "Spare", type: "PC" },
  { model: "mini", label: "Home", type: "server" },
  { model: "rental", label: "Rented", type: "server" },
];
const joinTimes = [350, 1200];

function Fleet() {
  const { ref, step } = useSequence<HTMLDivElement>(joinTimes);
  return (
    <div ref={ref} className="fleet board" data-count={step + 1}>
      <div className="machines">
        {machines.map(({ model, label, type }, index) => (
          <Fragment key={model}>
            {index > 0 && (
              <div
                aria-hidden="true"
                className={index === 2 ? "cable second" : "cable"}
              >
                <i />
              </div>
            )}
            <div className="machine">
              <i aria-hidden="true" className={`model ${model}`} />
              <h3>
                {label} <span>{type}</span>
              </h3>
            </div>
          </Fragment>
        ))}
      </div>
    </div>
  );
}

function Requirements() {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  return (
    <div
      onKeyDown={(event) => {
        if (open && event.key === "Escape") {
          setOpen(false);
          trigger.current?.focus();
        }
      }}
    >
      <div className="spread hint">
        <span>One setup, wherever they live.</span>
        <button
          type="button"
          ref={trigger}
          id="aboutServers"
          aria-expanded={open}
          aria-controls="requirements"
          onClick={() => setOpen(!open)}
        >
          What can I connect?
          <svg className="i" viewBox="0 0 24 24" aria-hidden="true">
            <path d="M4 12h16M12 4v16" />
          </svg>
        </button>
      </div>
      <div id="requirements" inert={!open}>
        <div>
          <div className="requirementsInner">
            <p>
              Connect physical or virtual servers that can run Talos Linux.{" "}
              <strong>Back up your files first.</strong> Installing Talos
              replaces the current operating system and can erase the selected
              disk.
            </p>
            <a
              className="more"
              href={`${repository}/blob/main/infrastructure/bootstrap/installation/README.md`}
            >
              Setup guide <Icon name="out" />
            </a>
          </div>
        </div>
      </div>
    </div>
  );
}

export function Servers() {
  return (
    <section
      className="block wrap"
      id="cluster"
      aria-labelledby="servers-title"
    >
      <div className="head">
        <Kicker number="01">Servers</Kicker>
        <h2 id="servers-title">Connect your existing servers.</h2>
      </div>
      <Fleet />
      <Requirements />
    </section>
  );
}
